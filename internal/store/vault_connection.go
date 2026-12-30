// Purely offline: reads only the database `secret` table and never prints or returns a secret value.

//nolint:misspell // secret nature and enum names shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

const gmailCalendarScope = "https://www.googleapis.com/auth/calendar"

type ConnectionStateResult struct {
	Provider      string
	Kind          string
	Valid         bool
	Connected     bool
	ExpiresAt     *string
	Scopes        []string
	AgendaEnabled bool
	Warning       string
	Err           *string
	Send          string
	Account       string
	Phone         string
	StoredIn      string
	Settings      []string
}

func normalizeAppSettings(raw map[string]any) (map[string]string, bool) {
	if raw == nil {
		return nil, false
	}
	out := make(map[string]string, len(raw))
	for key, item := range raw {
		text := ""
		if item != nil {
			text = fmt.Sprintf("%v", item)
		}
		out[strings.ToUpper(strings.TrimSpace(key))] = text
	}
	return out, true
}

func hasGmailCalendarScope(token map[string]any) bool {
	if token == nil {
		return false
	}
	scopeText, _ := token["scope"].(string)
	for _, raw := range strings.Fields(scopeText) {
		if raw == gmailCalendarScope {
			return true
		}
		parts := strings.Split(raw, "/")
		short := parts[len(parts)-1]
		if short == "calendar" || short == "calendar.events" {
			return true
		}
	}
	return false
}

func isValidPort(raw string) bool {
	_, err := strconv.Atoi(raw)
	return err == nil
}

func validateConnectionURL(res *ConnectionStateResult, checkURL func(string) error, rawURL string) bool {
	if checkURL == nil {
		return true
	}
	if err := checkURL(rawURL); err != nil {
		msg := err.Error()
		res.Err = &msg
		return false
	}
	return true
}

// An empty account is the default one; a nil checkURL validates no URL.
func (d *DB) ConnectionState(ctx context.Context, provider, account, defaultCountryCode string,
	checkURL func(string) error, now time.Time, tr *core.Translator, loc *time.Location) (*ConnectionStateResult, error) {
	descriptor, known := core.ConnectorDescriptorOf(provider)
	if !known {
		return nil, fmt.Errorf("unsupported connector %q", provider)
	}
	switch descriptor.State {
	case core.StateDemo:
		return &ConnectionStateResult{Provider: "demo", Kind: "demo", Valid: true, Scopes: []string{}}, nil
	case core.StateM365:
		return d.m365ConnectionState(ctx, account, now, tr, loc)
	case core.StateGmail:
		return d.gmailConnectionState(ctx, account, now, tr, loc)
	case core.StateLark:
		return d.larkConnectionState(ctx, account, now, tr, loc)
	case core.StateIMAP:
		return d.imapConnectionState(ctx, account, tr)
	case core.StateJMAP:
		return d.jmapConnectionState(ctx, account, checkURL, tr)
	case core.StateCalDAV:
		return d.caldavConnectionState(ctx, account, checkURL, tr)
	case core.StateSMS:
		return d.smsConnectionState(ctx, account, defaultCountryCode, checkURL, tr)
	case core.StateBridge:
		return d.bridgeConnectionState(ctx, provider, account, defaultCountryCode, checkURL, tr)
	case core.StateMattermost:
		return d.mattermostConnectionState(ctx, account, checkURL, tr)
	case core.StateBluesky:
		return d.blueskyConnectionState(ctx, account, checkURL, tr)
	case core.StateSlack:
		return d.slackConnectionState(ctx, account, checkURL, tr)
	default:
		return nil, fmt.Errorf("unsupported connector %q", provider)
	}
}

func (d *DB) m365ConnectionState(ctx context.Context, account string, now time.Time,
	tr *core.Translator, loc *time.Location) (*ConnectionStateResult, error) {
	rights, _, _ := d.tokenRightsForAccount(ctx, "m365", account, now, tr, loc)
	appRaw, err := NewVault(d, account).Read(ctx, "m365", "app")
	if err != nil {
		return nil, err
	}
	valid := rights.Valid != nil && *rights.Valid
	return &ConnectionStateResult{
		Provider:  "m365",
		Kind:      "m365",
		Valid:     valid,
		ExpiresAt: rights.ExpiresAt,
		Scopes:    rights.Scopes,
		Err:       rights.Err,
		Settings:  MaskedKeys(appRaw),
	}, nil
}

func (d *DB) gmailConnectionState(ctx context.Context, account string, now time.Time,
	tr *core.Translator, loc *time.Location) (*ConnectionStateResult, error) {
	rights, token, _ := d.tokenRightsForAccount(ctx, "gmail", account, now, tr, loc)
	appRaw, err := NewVault(d, account).Read(ctx, "gmail", "app")
	if err != nil {
		return nil, err
	}
	settings, _ := normalizeAppSettings(appRaw)
	send := "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	if strings.EqualFold(strings.TrimSpace(settings["ENVOI"]), "direct") {
		send = "direct"
	}
	valid := rights.Valid != nil && *rights.Valid
	agendaOK := hasGmailCalendarScope(token)
	warning := ""
	if valid && !agendaOK {
		warning = tr.M("msg.gmail_auth.calendar_scope_missing")
	}
	return &ConnectionStateResult{
		Provider:      "gmail",
		Kind:          "gmail",
		Valid:         valid,
		ExpiresAt:     rights.ExpiresAt,
		Scopes:        rights.Scopes,
		AgendaEnabled: agendaOK,
		Warning:       warning,
		Err:           rights.Err,
		Send:          send,
		Settings:      MaskedKeys(appRaw),
	}, nil
}

func (d *DB) larkConnectionState(ctx context.Context, account string, now time.Time,
	tr *core.Translator, loc *time.Location) (*ConnectionStateResult, error) {
	rights, _, _ := d.tokenRightsForAccount(ctx, "lark", account, now, tr, loc)
	appRaw, err := NewVault(d, account).Read(ctx, "lark", "app")
	if err != nil {
		return nil, err
	}
	settings, _ := normalizeAppSettings(appRaw)
	send := "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	if strings.EqualFold(strings.TrimSpace(settings["ENVOI"]), "direct") {
		send = "direct"
	}
	valid := rights.Valid != nil && *rights.Valid
	return &ConnectionStateResult{
		Provider:  "lark",
		Kind:      "lark",
		Valid:     valid,
		ExpiresAt: rights.ExpiresAt,
		Scopes:    rights.Scopes,
		Err:       rights.Err,
		Send:      send,
		Settings:  MaskedKeys(appRaw),
	}, nil
}

func (d *DB) imapConnectionState(ctx context.Context, account string, tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "imap", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "imap",
		Kind:     "imap",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	fail := func(msg string) *ConnectionStateResult {
		res.Err = &msg
		return res
	}
	if !present {
		return fail(tr.M("msg.imap_auth.env_file_missing")), nil
	}
	imapHost := strings.TrimSpace(settings["IMAP_HOST"])
	imapUser := strings.TrimSpace(settings["IMAP_USER"])
	imapPass := settings["IMAP_PASSWORD"]
	if imapHost == "" || imapUser == "" || imapPass == "" {
		return fail(tr.M("msg.imap_auth.required_settings")), nil
	}
	for _, key := range []string{"IMAP_PORT", "SMTP_PORT"} {
		if raw := strings.TrimSpace(settings[key]); raw != "" && !isValidPort(raw) {
			return fail(tr.T("msg.imap_auth.invalid_port")), nil
		}
	}
	fromEmail := strings.TrimSpace(settings["FROM_EMAIL"])
	if fromEmail == "" {
		fromEmail = imapUser
	}
	send := strings.ToLower(strings.TrimSpace(settings["ENVOI"]))
	if send == "" {
		send = "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	}
	scopes := []string{"imap:read", "imap:drafts"}
	if send == "direct" {
		scopes = append(scopes, "smtp:send")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Account = strings.ToLower(fromEmail)
	res.Send = send
	return res, nil
}

func (d *DB) jmapConnectionState(ctx context.Context, account string, checkURL func(string) error,
	tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "jmap", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "jmap",
		Kind:     "jmap",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	if !present || strings.TrimSpace(settings["JMAP_TOKEN"]) == "" {
		msg := tr.M("msg.jmap.settings_missing", core.StringParam("cles", "JMAP_TOKEN")) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	if rawURL := strings.TrimSpace(settings["JMAP_SESSION_URL"]); rawURL != "" {
		if !validateConnectionURL(res, checkURL, rawURL) {
			return res, nil
		}
	}
	send := strings.ToLower(strings.TrimSpace(settings["ENVOI"]))
	if send == "" {
		send = "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	}
	scopes := []string{"jmap:read", "jmap:drafts"}
	if send == "direct" {
		scopes = append(scopes, "jmap:send")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Account = strings.ToLower(strings.TrimSpace(settings["FROM_EMAIL"]))
	res.Send = send
	return res, nil
}

func (d *DB) caldavConnectionState(ctx context.Context, account string, checkURL func(string) error,
	tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "caldav", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "caldav",
		Kind:     "caldav",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	required := []string{"CALDAV_URL", "CALDAV_USER", "CALDAV_PASSWORD"}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M("msg.caldav.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	if !validateConnectionURL(res, checkURL, settings["CALDAV_URL"]) {
		return res, nil
	}
	send := strings.ToLower(strings.TrimSpace(settings["ENVOI"]))
	if send == "" {
		send = "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	}
	scopes := []string{"caldav:read"}
	if send == "direct" {
		scopes = append(scopes, "caldav:write")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Account = strings.ToLower(strings.TrimSpace(cmp.Or(settings["CALDAV_EMAIL"], settings["CALDAV_USER"])))
	res.Send = send
	return res, nil
}

func validMattermostConnectionURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return parsed.RawQuery == "" && parsed.Fragment == ""
}

func (d *DB) mattermostConnectionState(ctx context.Context, account string, checkURL func(string) error,
	tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "mattermost", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "mattermost",
		Kind:     "mattermost",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	required := []string{"MATTERMOST_URL", "MATTERMOST_TOKEN"}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M("msg.mattermost.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	rawURL := strings.TrimRight(strings.TrimSpace(settings["MATTERMOST_URL"]), "/")
	if strings.HasSuffix(strings.ToLower(rawURL), "/api/v4") {
		rawURL = strings.TrimRight(rawURL[:len(rawURL)-len("/api/v4")], "/")
	}
	if !validateConnectionURL(res, checkURL, rawURL) {
		return res, nil
	}
	if !validMattermostConnectionURL(rawURL) {
		msg := tr.M("msg.mattermost.invalid_url")
		res.Err = &msg
		return res, nil
	}
	send := "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	if strings.EqualFold(strings.TrimSpace(settings["ENVOI"]), "direct") {
		send = "direct"
	}
	scopes := []string{"mattermost:read"}
	if send == "direct" {
		scopes = append(scopes, "mattermost:write")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Send = send
	return res, nil
}

func (d *DB) blueskyConnectionState(ctx context.Context, account string, checkURL func(string) error,
	tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "bluesky", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "bluesky",
		Kind:     "bluesky",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	required := []string{"BLUESKY_HANDLE", "BLUESKY_APP_PASSWORD"}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M("msg.bluesky.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	rawURL := strings.TrimRight(strings.TrimSpace(settings["BLUESKY_PDS_URL"]), "/")
	if rawURL == "" {
		rawURL = "https://bsky.social"
	}
	if strings.HasSuffix(strings.ToLower(rawURL), "/xrpc") {
		rawURL = strings.TrimRight(rawURL[:len(rawURL)-len("/xrpc")], "/")
	}
	if !validateConnectionURL(res, checkURL, rawURL) {
		return res, nil
	}
	if !validMattermostConnectionURL(rawURL) {
		msg := tr.M("msg.bluesky.invalid_url")
		res.Err = &msg
		return res, nil
	}
	send := "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	if strings.EqualFold(strings.TrimSpace(settings["ENVOI"]), "direct") {
		send = "direct"
	}
	scopes := []string{"bluesky:read"}
	if send == "direct" {
		scopes = append(scopes, "bluesky:write")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Send = send
	return res, nil
}

func (d *DB) smsConnectionState(ctx context.Context, account, defaultCountryCode string,
	checkURL func(string) error, tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "sms_gateway", "app")
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "sms_gateway",
		Kind:     "sms_gateway",
		Scopes:   []string{},
		Settings: MaskedKeys(appRaw),
	}
	required := []string{"SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD"}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M("msg.sms_gateway.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	if !validateConnectionURL(res, checkURL, settings["SMS_GATEWAY_URL"]) {
		return res, nil
	}
	send := strings.ToLower(strings.TrimSpace(settings["ENVOI"]))
	scopes := []string{"sms:read"}
	if send == "direct" {
		scopes = append(scopes, "sms:send")
	}
	phone, _ := core.TryNormalizePhoneNumber(strings.TrimSpace(settings["SMS_GATEWAY_PHONE"]), nil, defaultCountryCode)
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Send = send
	res.Phone = phone
	return res, nil
}

func (d *DB) bridgeConnectionState(ctx context.Context, provider, account, defaultCountryCode string,
	checkURL func(string) error, tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, provider, "app")
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: provider,
		Kind:     "bridge_invalid",
		Scopes:   []string{},
		Settings: MaskedKeys(appRaw),
	}
	var missingMsgKey string
	var required []string
	var urlKey string
	switch provider {
	case "whatsapp":
		missingMsgKey = "msg.whatsapp.settings_missing"
		required = []string{"WHATSAPP_URL"}
		urlKey = "WHATSAPP_URL"
	case "gmessages":
		missingMsgKey = "msg.gmessages.settings_missing"
		required = []string{"GMESSAGES_URL", "GMESSAGES_TOKEN"}
		urlKey = "GMESSAGES_URL"
	}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M(missingMsgKey, core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	if !validateConnectionURL(res, checkURL, settings[urlKey]) {
		return res, nil
	}
	send := strings.ToLower(strings.TrimSpace(settings["ENVOI"]))
	if settings["ENVOI"] == "" {
		send = "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	}
	res.Scopes = []string{provider + ":read"}
	if send == "direct" {
		res.Scopes = append(res.Scopes, provider+":send")
	}
	res.Valid = true
	res.Kind = "bridge_live"
	res.Send = send
	res.Phone, _ = core.TryNormalizePhoneNumber(settings[strings.ToUpper(provider)+"_PHONE"], nil, defaultCountryCode)
	return res, nil
}
