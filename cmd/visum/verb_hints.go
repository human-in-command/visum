package main

var unknownVerbHintKeys = map[string]string{
	"checkpoint status": "hint.checkpoint",
	"checkpoint show":   "hint.checkpoint",
	"checkpoint run":    "hint.checkpoint",
	"checkpoint done":   "hint.checkpoint",
	"checkpoint open":   "hint.checkpoint",
	"message list":      "hint.message-list",
	"message read":      "hint.message-read",
	"message get":       "hint.message-read",
	"message open":      "hint.message-read",
	"message view":      "hint.message-read",
	"delivery list":     "hint.delivery-list",
	"register list":     "hint.register-list",
}

func unknownVerbHint(object, verb string) string {
	key, ok := unknownVerbHintKeys[object+" "+verb]
	if !ok {
		return ""
	}
	return helpTranslator().TOr(key, "")
}
