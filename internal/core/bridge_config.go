package core

import "strings"

var bridgeKeyOrder = []string{"cmd", "owner_channel", "owner_author"}

// A key is missing when it is empty.
func BridgeMissingKeys(conf Config, requested ...string) []string {
	if conf == nil {
		return nil
	}
	mode, _ := conf.Value("notification", "mode")
	verify, _ := conf.Value("approval", "verify")
	needed := map[string]bool{}
	for _, key := range requested {
		needed[key] = true
	}
	if configChoice(mode, "notes") == "bridge" || configChoice(verify, ApprovalVerifyNone) == "bridge" {
		needed["cmd"], needed["owner_channel"] = true, true
	}
	if configChoice(verify, ApprovalVerifyNone) == "bridge" {
		needed["owner_author"] = true
	}
	missing := []string{}
	for _, key := range bridgeKeyOrder {
		value, _ := conf.Value("bridge", key)
		if needed[key] && pythonStrip(value) == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

func BridgeMissingText(missing []string) string {
	parts := make([]string, len(missing))
	for i, key := range missing {
		parts[i] = "[bridge] " + key
	}
	return strings.Join(parts, ", ")
}

// Names every missing key in one error, the same error as RequiredSetting.
func RequiredBridgeSetting(conf Config, key, path string, tr *Translator, alsoRequested ...string) (string, error) {
	value := ""
	if conf != nil {
		raw, _ := conf.Value("bridge", key)
		value = pythonStrip(raw)
	}
	if value != "" {
		return value, nil
	}
	missing := BridgeMissingKeys(conf, append([]string{key}, alsoRequested...)...)
	return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.config.pont_incomplet",
		StringParam("cles", BridgeMissingText(missing)), StringParam("chemin", path))}
}
