// What the control bridge needs from `assistant.ini`, read as one whole: a call that finds a bridge key empty
// names every key the configuration still lacks, not the first one. Pure: a configuration in, key names out.

package core

import "strings"

// bridgeKeyOrder is the order the missing bridge keys are listed in: the command first, then the owner's thread, then
// the author a verified approval must come from.
var bridgeKeyOrder = []string{"cmd", "owner_channel", "owner_author"}

// BridgeMissingKeys lists the `[bridge]` keys the configuration still lacks, in the order of bridgeKeyOrder.
// What it needs follows what is enabled: the command and the owner's thread as soon as `[notification] mode` or
// `[approval] verify` is `bridge`, the owner's author when `verify` is `bridge`; the keys a call asks for
// (requested) count too, so a call that reads both of them hears about both. A key is missing when it is empty.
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

// BridgeMissingText names missing keys the way the file spells them: `[bridge] cmd, [bridge] owner_channel`.
func BridgeMissingText(missing []string) string {
	parts := make([]string, len(missing))
	for i, key := range missing {
		parts[i] = "[bridge] " + key
	}
	return strings.Join(parts, ", ")
}

// RequiredBridgeSetting is a required `[bridge]` setting. When it is empty, the one error names every key the
// configuration lacks (the same configuration error as RequiredSetting) and points to the help page of the bridge.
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
