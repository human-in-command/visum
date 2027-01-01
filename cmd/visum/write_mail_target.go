package main

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func readMailSpaces(native nativeRead, isTrial bool) (*core.INIFile, core.SpaceAccounts, error) {
	var spaces core.SpaceAccounts
	if native.conf != nil {
		var err error
		spaces, err = readHeldSpaces(native, native.conf)
		if err != nil {
			return nil, core.SpaceAccounts{}, &core.AppError{Code: "config_invalide", Reason: err.Error()} //nolint:misspell // internal error code
		}
	}
	conf := native.conf
	if isTrial {
		tz := ""
		if conf != nil {
			tz = conf.Opt("general", core.KeyTimezone)
		}
		conf = core.DemoINI(native.rt.lang, tz)
		spaces, _ = readHeldSpaces(native, conf)
	}
	return conf, spaces, nil
}

func resolveMailCreateTarget(ctx context.Context, native nativeRead, v *leafValues,
	isTrial bool) (mailOpenPlan, error) {
	conf, spaces, err := readMailSpaces(native, isTrial)
	if err != nil {
		return mailOpenPlan{}, err
	}
	prov, accCfg, err := pickMailCreateProvider(conf, native.rt.tr, spaces, mailFiltersOf(v), isTrial)
	if err != nil {
		return mailOpenPlan{}, err
	}
	if isTrial && v.text("compte") == "" && v.text("connecteur") == "" { //nolint:misspell // internal dest names
		account, err := trialReachAccount(ctx, native, "")
		if err != nil {
			return mailOpenPlan{}, err
		}
		if account != nil {
			prov, accCfg = demo.Name, trialKeyAccount(account)
		}
	}
	var accountID *int64
	if accCfg != nil {
		if err := requireRoutedAccount(ctx, native, accCfg); err != nil {
			return mailOpenPlan{}, err
		}
		if accountID, err = channelAccountID(ctx, native, accCfg.Slug, isTrial); err != nil {
			return mailOpenPlan{}, err
		}
	}
	channel, err := native.db.FindNewMailChannel(ctx, prov, accountID)
	if err != nil {
		return mailOpenPlan{}, err
	}
	return mailOpenPlan{
		operation: core.MailCreate, provider: prov, accountCfg: accCfg, spaces: spaces, native: true, channel: channel,
	}, nil
}

func channelAccountID(ctx context.Context, native nativeRead, slug string, trial bool) (*int64, error) {
	if trial {
		reach, err := trialReachAccount(ctx, native, "")
		if err != nil || reach == nil {
			return nil, err
		}
	}
	return native.db.AccountIDBySlug(ctx, slug)
}

func resolveMailChannelTarget(ctx context.Context, native nativeRead, mailOp string, isTrial bool,
	msg *store.PreflightMessageRow, channel *store.PreflightChannelFull) (mailOpenPlan, error) {
	conf, spaces, err := readMailSpaces(native, isTrial)
	if err != nil {
		return mailOpenPlan{}, err
	}
	if channel.AccountID != nil {
		slug, provider, found, err := native.db.AccountOfID(ctx, *channel.AccountID)
		if err != nil {
			return mailOpenPlan{}, err
		}
		if found {
			accCfg := findAccountBySlug(spaces.Accounts, slug)
			if accCfg == nil {
				accCfg = &core.Compte{Slug: slug, Provider: provider}
			}
			return mailOpenPlan{
				operation: mailOp, provider: cmp.Or(provider, channel.System), accountCfg: accCfg,
				spaces: spaces, native: true, channel: channel, msg: msg,
			}, nil
		}
	}
	if channel.System != "" {
		return mailOpenPlan{
			operation: mailOp, provider: channel.System, spaces: spaces, native: true, channel: channel, msg: msg,
		}, nil
	}
	prov, accCfg := defaultChannelProvider(conf, spaces, isTrial)
	return mailOpenPlan{
		operation: mailOp, provider: prov, accountCfg: accCfg, spaces: spaces, native: true, channel: channel, msg: msg,
	}, nil
}

func findAccountBySlug(accounts []core.Compte, slug string) *core.Compte {
	for i := range accounts {
		if accounts[i].Slug == slug {
			acc := accounts[i]
			return &acc
		}
	}
	return nil
}

func defaultChannelProvider(conf *core.INIFile, spaces core.SpaceAccounts, isTrial bool) (string, *core.Compte) {
	if isTrial {
		return demo.Name, nil
	}
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	if active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true); len(active) > 0 {
		acc := active[0]
		return acc.Provider, &acc
	}
	if conf != nil {
		return activeSystemOf(conf), nil
	}
	return m365.Name, nil
}

func pickMailCreateProvider(conf *core.INIFile, tr *core.Translator, spaces core.SpaceAccounts,
	filter core.AccountFilter, isTrial bool) (string, *core.Compte, error) {
	bySlug := map[string]core.Espace{}
	for _, e := range spaces.Spaces {
		bySlug[e.Slug] = e
	}
	if strings.TrimSpace(filter.Account) != "" || strings.TrimSpace(filter.Connector) != "" {
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, false)
		if len(filt) > 1 {
			slugs := make([]string, len(filt))
			for i, c := range filt {
				slugs[i] = c.Slug
			}
			return "", nil, &core.AppError{
				Code:   "reference_ambigue",
				Reason: tr.T("msg.connecteurs.several_accounts_match", core.StringParam("accounts", strings.Join(slugs, ", "))),
			}
		}
		if len(filt) == 1 {
			c := filt[0]
			return c.Provider, &c, nil
		}
		return cmp.Or(strings.TrimSpace(filter.Account), strings.TrimSpace(filter.Connector)), nil, nil
	}
	if strings.TrimSpace(filter.Space) != "" || strings.TrimSpace(filter.Category) != "" || strings.TrimSpace(filter.Tool) != "" {
		filt := core.FilterAccounts(spaces.Accounts, bySlug, filter, true)
		if len(filt) == 0 {
			return "", nil, &core.AppError{Code: "introuvable", Reason: tr.T("msg.connecteurs.no_active_account_matches")}
		}
		c := filt[0]
		return c.Provider, &c, nil
	}
	if isTrial {
		return demo.Name, core.TrialMailAccount(spaces, demo.Name), nil
	}
	active := core.FilterAccounts(spaces.Accounts, bySlug, core.AccountFilter{}, true)
	if len(active) > 0 {
		c := active[0]
		return c.Provider, &c, nil
	}
	if conf != nil {
		return activeSystemOf(conf), nil, nil
	}
	return m365.Name, nil, nil
}

// A chat or SMS connector failing only for absent bridge settings becomes an offline stub, so that a
// mail write is refused for what it asks, not for the bridge sign-in.
func openMailConnector(native nativeRead, provider string, account *core.Compte, isTrial bool) (core.ConnectorRead, error) {
	registry, err := newConnectorRegistry(native.rt.tr, isTrial || provider == demo.Name)
	if err != nil {
		return nil, err
	}
	conn, err := openConnector(native.db, registry, provider, account, connectors.Environment{
		Config: native.conf, Clock: nativeClock{native.now}, Translator: native.rt.tr,
	})
	if err == nil {
		return conn, nil
	}
	if !isTrial && slices.Contains(core.PlainTextConnectors, provider) {
		var connErr *core.ConnectorError
		if errors.As(err, &connErr) && connErr.Code == core.CodeAuthRequired {
			var ownerErr error
			if provider == smsgateway.Name {
				ownerErr = connErr
			}
			return nonMailStubConnector{provider: provider, ownerErr: ownerErr, tr: native.rt.tr}, nil
		}
	}
	return nil, err
}

type nonMailStubConnector struct {
	provider string
	ownerErr error
	tr       *core.Translator
}

func (c nonMailStubConnector) Capabilities() core.ConnectorCapabilities {
	return core.ConnectorCapabilities{Source: c.provider, Label: c.provider, CanRead: true}
}

func (c nonMailStubConnector) unsupportedErr() error {
	return core.CapabilityMissingError(c.provider, "", c.tr)
}

func (c nonMailStubConnector) Rights(context.Context) (core.ConnectorRights, error) {
	return core.ConnectorRights{}, c.unsupportedErr()
}

func (c nonMailStubConnector) Owner(context.Context) (core.SourceAccount, error) {
	if c.ownerErr != nil {
		return core.SourceAccount{}, c.ownerErr
	}
	return core.SourceAccount{}, nil
}

func (c nonMailStubConnector) Collect(context.Context, core.CollectRequest) (core.Collection, error) {
	return core.Collection{}, c.unsupportedErr()
}

func (c nonMailStubConnector) ReadChat(context.Context, core.ChatQuery) ([]core.SourceMessage, error) {
	return nil, c.unsupportedErr()
}

func (c nonMailStubConnector) ReadMail(context.Context, string) (core.SourceMessage, error) {
	return core.SourceMessage{}, c.unsupportedErr()
}

func (c nonMailStubConnector) ChatMembers(context.Context, string) ([]core.SourcePerson, error) {
	return nil, c.unsupportedErr()
}

func (c nonMailStubConnector) ListAttachments(context.Context, string) ([]core.SourceFile, error) {
	return nil, c.unsupportedErr()
}

func (c nonMailStubConnector) ReadAttachment(context.Context, core.AttachmentQuery) (core.AttachmentContent, error) {
	return core.AttachmentContent{}, c.unsupportedErr()
}
