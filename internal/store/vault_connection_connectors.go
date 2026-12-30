package store

import (
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

func (d *DB) slackConnectionState(ctx context.Context, account string, checkURL func(string) error,
	tr *core.Translator) (*ConnectionStateResult, error) {
	appRaw, err := NewVault(d, account).Read(ctx, "slack", "app")
	if err != nil {
		return nil, err
	}
	dbPath, err := d.DatabaseListPath(ctx)
	if err != nil {
		return nil, err
	}
	settings, present := normalizeAppSettings(appRaw)
	res := &ConnectionStateResult{
		Provider: "slack",
		Kind:     "slack",
		Scopes:   []string{},
		StoredIn: dbPath,
		Settings: MaskedKeys(appRaw),
	}
	required := []string{"SLACK_TOKEN"}
	if missing := missingSettings(settings, present, required); len(missing) > 0 {
		msg := tr.M("msg.slack.settings_missing", core.StringParam("cles", strings.Join(missing, ", "))) //nolint:misspell // locale parameter name
		res.Err = &msg
		return res, nil
	}
	rawURL := strings.TrimRight(strings.TrimSpace(settings["SLACK_API_URL"]), "/")
	if rawURL == "" {
		rawURL = "https://slack.com/api"
	}
	if !validateConnectionURL(res, checkURL, rawURL) {
		return res, nil
	}
	if !validMattermostConnectionURL(rawURL) {
		msg := tr.M("msg.slack.invalid_url")
		res.Err = &msg
		return res, nil
	}
	send := "brouillon" //nolint:misspell // stored internal send mode, shared with Python
	if strings.EqualFold(strings.TrimSpace(settings["ENVOI"]), "direct") {
		send = "direct"
	}
	scopes := []string{"slack:read"}
	if send == "direct" {
		scopes = append(scopes, "slack:write")
	}
	res.Valid = true
	res.Connected = true
	res.Scopes = scopes
	res.Send = send
	return res, nil
}
