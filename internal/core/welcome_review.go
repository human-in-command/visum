package core

import (
	"strconv"
	"strings"
)

type ReviewCommand struct {
	Setting string
	Program string
}

type ReviewFacts struct {
	FollowToConfirm   int
	MailFieldsMissing int
	MandatesToVerify  []int64
	MissingCommands   []ReviewCommand
}

func WelcomeReviewList(tr *Translator, facts ReviewFacts) []Value {
	prog := tr.progOrDefault()
	items := []Value{}
	if facts.FollowToConfirm > 0 {
		items = append(items, reviewCountItem(tr, "follow_to_confirm", facts.FollowToConfirm,
			prog+" follow list", "accueil.revue.suivi"))
	}
	if facts.MailFieldsMissing > 0 {
		items = append(items, reviewCountItem(tr, "mail_fields_missing", facts.MailFieldsMissing,
			prog+" message refetch-mail-fields --count", "accueil.revue.mails"))
	}
	if len(facts.MandatesToVerify) > 0 {
		items = append(items, reviewMandatesItem(tr, facts.MandatesToVerify, prog+" mandate list"))
	}
	for _, missing := range facts.MissingCommands {
		items = append(items, reviewMissingItem(tr, missing))
	}
	return items
}

func reviewCountItem(tr *Translator, kind string, n int, command, key string) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "kind", Value: StringValue(kind)},
		Field{Key: "count", Value: IntValue(int64(n))},
		Field{Key: "command", Value: StringValue(command)},
		Field{Key: "text", Value: StringValue(tr.T(key,
			IntParam("n", int64(n)), StringParam("commande", command)))},
	))
}

func reviewMandatesItem(tr *Translator, ids []int64, command string) Value {
	values := make([]Value, len(ids))
	refs := make([]string, len(ids))
	for i, id := range ids {
		values[i] = IntValue(id)
		refs[i] = "#" + strconv.FormatInt(id, 10)
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "kind", Value: StringValue("mandate_to_verify")},
		Field{Key: "count", Value: IntValue(int64(len(ids)))},
		Field{Key: "ids", Value: ListValue(values)},
		Field{Key: "command", Value: StringValue(command)},
		Field{Key: "text", Value: StringValue(tr.T("accueil.revue.mandats",
			IntParam("n", int64(len(ids))), StringParam("ids", strings.Join(refs, ", ")),
			StringParam("commande", command)))},
	))
}

func reviewMissingItem(tr *Translator, missing ReviewCommand) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "kind", Value: StringValue("command_missing")},
		Field{Key: "setting", Value: StringValue(missing.Setting)},
		Field{Key: "program", Value: StringValue(missing.Program)},
		Field{Key: "text", Value: StringValue(tr.T("accueil.revue.commande",
			StringParam("reglage", missing.Setting), StringParam("programme", missing.Program)))},
	))
}
