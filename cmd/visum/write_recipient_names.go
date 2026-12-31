package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func confirmedRecipients(ctx context.Context, db *store.DB, stored string) ([]string, error) {
	var kept []struct {
		ID      *int64 `json:"personne_id"` //nolint:misspell // stored key shared with Python
		Name    string `json:"nom"`         //nolint:misspell // stored key shared with Python
		Address string `json:"adresse"`     //nolint:misspell // stored key shared with Python
	}
	if stored == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(stored), &kept); err != nil {
		return nil, fmt.Errorf("the stored pre-flight recipients are unreadable: %w", err)
	}
	var names []string
	for _, k := range kept {
		name := k.Name
		if k.ID != nil {
			shown, err := db.ShownPersonName(ctx, *k.ID)
			if err != nil {
				return nil, err
			}
			if shown == "" {
				name = ""
			}
		} else if k.Address != "" {
			name = ""
		}
		label := core.RecipientLabel(name, k.Address)
		if label != "" {
			names = append(names, label)
		}
	}
	return names, nil
}

func namedRecipients(ctx context.Context, db *store.DB, r core.MailRecipients) (core.MailRecipients, error) {
	name := func(addresses []string) ([]string, error) {
		out := make([]string, len(addresses))
		for i, address := range addresses {
			shown, err := db.ShownNameOfAddress(ctx, strings.ToLower(address))
			if err != nil {
				return nil, err
			}
			out[i] = core.RecipientLabel(shown, address)
		}
		return out, nil
	}
	var out core.MailRecipients
	var err error
	if out.To, err = name(r.To); err != nil {
		return out, err
	}
	if out.Cc, err = name(r.Cc); err != nil {
		return out, err
	}
	out.Bcc, err = name(r.Bcc)
	return out, err
}

func (r *preflightOpenRun) requestedNames(ctx context.Context, people []store.PreflightPersonRow) []core.Value {
	refs := slices.Concat(r.effectiveRecipients(), r.v.all("to"), r.v.all("cc"), r.v.all("bcc"),
		r.v.all("invite"), r.v.all("facultatif")) //nolint:misspell // internal dest name
	named := map[int64]bool{}
	for _, p := range people {
		named[p.ID] = true
	}
	if r.agendaPrep != nil {
		for _, invitee := range r.agendaPrep.InviteeDetails {
			if invitee.PersonID != nil {
				named[*invitee.PersonID] = true
			}
		}
	}
	var out []core.Value
	seen := map[string]bool{}
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if _, err := strconv.ParseInt(ref, 10, 64); err == nil || ref == "" || strings.Contains(ref, "@") || seen[ref] {
			continue
		}
		seen[ref] = true
		pe, err := r.native.db.ResolvePersonExact(ctx, ref, r.native.rt.tr)
		if err != nil || !named[pe.ID] || ref == pe.Name || ref == pe.Slug {
			continue
		}
		out = append(out, objectOf(
			fld("demande", core.StringValue(ref)),    //nolint:misspell // internal key, translated at the boundary
			fld("retenu", core.StringValue(pe.Name)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	return out
}
