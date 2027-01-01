// CalDAV (RFC 4791) calendar connector: identity, capabilities, registration, and ports.
package caldav

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/core"
)

const (
	maxAnswerBytes = 16 << 20
)

type Connector struct {
	env      connectors.Environment
	settings settings
	http     *connectors.Client
	tr       *core.Translator

	calMu     sync.Mutex
	calendars []caldavCalendar
}

var (
	_ core.ConnectorRead          = (*Connector)(nil)
	_ core.ConnectorWrite         = (*Connector)(nil)
	_ core.ConnectorSendMode      = (*Connector)(nil)
	_ core.ConnectorCalendarRead  = (*Connector)(nil)
	_ core.ConnectorCalendarWrite = (*Connector)(nil)
)

func (*Connector) String() string { return "caldav.Connector(source=" + Name + ")" }

func (c *Connector) GoString() string { return c.String() }

func (c *Connector) Format(state fmt.State, _ rune) { _, _ = io.WriteString(state, c.String()) }

func (c *Connector) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

func Register(registry *connectors.Registry, tr *core.Translator) error {
	return registry.RegisterWithCapabilities(Name, Open, (&Connector{}).Capabilities(), tr)
}

func Open(env connectors.Environment) (core.ConnectorRead, error) {
	loaded, err := loadSettings(env)
	if err != nil {
		return nil, err
	}
	client, err := env.NewClient(connectors.ClientOptions{
		MaxBytes: maxAnswerBytes,
		Retry:    connectors.DefaultReadRetry(),
	})
	if err != nil {
		return nil, &core.ConnectorError{
			Code:   core.CodeExternal,
			Reason: "connector “" + Name + "”: " + err.Error(),
		}
	}
	return &Connector{
		env:      env,
		settings: loaded,
		http:     client,
		tr:       env.Translator,
	}, nil
}

func (*Connector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{
		Source:            Name,
		Label:             Label,
		CanRead:           true,
		CanWrite:          true,
		CanSend:           true,
		SupportsPreflight: true,
		CalendarFilter:    true,
		RefPrefix:         RefPrefix,
	}
}

func (c *Connector) Rights(_ context.Context) (core.ConnectorRights, error) {
	loaded, err := loadSettings(c.env)
	if err != nil {
		var ce *core.ConnectorError
		if errors.As(err, &ce) && ce.Code == core.CodeAuthRequired {
			return core.ConnectorRights{
				Valid:   false,
				Scopes:  []string{},
				Problem: ce.Reason,
			}, nil //nolint:nilerr // auth/config errors are reported in ConnectorRights.Problem without failing Rights
		}
		return core.ConnectorRights{}, err
	}
	scopes := []string{"caldav:read"}
	if loaded.directSend {
		scopes = append(scopes, "caldav:write")
	}
	return core.ConnectorRights{
		Valid:  true,
		Scopes: scopes,
	}, nil
}

func (c *Connector) DraftOnly(_ context.Context) (bool, error) {
	return !c.settings.directSend, nil
}

func (c *Connector) Owner(_ context.Context) (core.SourceAccount, error) {
	addresses := []string{}
	if c.settings.ownerEmail != "" {
		addresses = []string{c.settings.ownerEmail}
	}
	return core.SourceAccount{
		AccountID: c.settings.user,
		Name:      c.settings.user,
		Mail:      c.settings.ownerEmail,
		Addresses: addresses,
	}, nil
}

func (c *Connector) ownerAddresses() []string {
	if c.settings.ownerEmail != "" {
		return []string{c.settings.ownerEmail}
	}
	return nil
}

func (c *Connector) unsupported() error {
	return &core.ConnectorError{
		Code:   core.CodeExternal,
		Reason: c.tr.M("msg.caldav.unsupported"),
	}
}

func (c *Connector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, c.unsupported()
}

func (c *Connector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupported()
}

func (c *Connector) ChatMembers(context.Context, string) ([]core.SourcePerson, error) {
	return nil, c.unsupported()
}

func (c *Connector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return nil, c.unsupported()
}

func (c *Connector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, c.unsupported()
}

func (c *Connector) SendChat(
	_ context.Context,
	authorization core.WriteAuthorization,
	message core.ChatMessageWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func (c *Connector) SendOwnerMail(
	_ context.Context,
	authorization core.WriteAuthorization,
	_ core.OwnerMailWrite,
) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, c.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{}, c.unsupported()
}

func zone(config core.Config) *time.Location {
	if config == nil {
		return nil
	}
	name, _ := config.Value("general", core.KeyTimezone)
	location, err := core.LoadLocation(name)
	if err != nil {
		return nil
	}
	return location
}

func encodeEventRef(calID, uid string) string {
	return calID + "::" + uid
}

func encodeOccurrenceRef(calID, uid string, startUTC time.Time) string {
	return calID + "::" + uid + "::" + startUTC.UTC().Format("20060102T150405Z")
}

func decodeEventRef(ref string) (calID, uid, occID string) {
	calID, uid, hasCalendar := strings.Cut(ref, "::")
	if !hasCalendar {
		return "", ref, ""
	}
	if i := strings.LastIndex(uid, "::"); i >= 0 {
		if _, err := time.Parse(icalUTCLayout, uid[i+2:]); err == nil {
			return calID, uid[:i], uid[i+2:]
		}
	}
	return calID, uid, ""
}

func hashCalendarSignature(
	ownerAnswer string,
	ownerOrganizes bool,
	shownAs string,
	allDay bool,
	eventType string,
	agendaID string,
	agendaName string,
	attendees []core.SourceAttendee,
) (string, error) {
	attValues := make([]core.Value, len(attendees))
	for i, att := range attendees {
		attValues[i] = core.ListValue([]core.Value{
			textOrNull(att.Mail),
			core.StringValue(att.Answer),
			core.StringValue(att.Role),
		})
	}
	return hashEventValues(
		core.StringValue(ownerAnswer), core.BoolValue(ownerOrganizes), core.StringValue(shownAs),
		core.BoolValue(allDay), core.StringValue(eventType), core.StringValue(agendaID),
		core.StringValue(agendaName), core.ListValue(attValues),
	)
}

func hashEventValues(parts ...core.Value) (string, error) {
	encoded, err := core.PythonJSON(core.ListValue(parts))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(encoded))
	return hex.EncodeToString(sum[:])[:eventSignatureLength], nil
}

func textOrNull(text string) core.Value {
	if text == "" {
		return core.NullValue()
	}
	return core.StringValue(text)
}
