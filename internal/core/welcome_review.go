package core

import (
	"slices"
	"strconv"
	"strings"
)

var ReviewKinds = []string{"follow_to_confirm", "mail_fields_missing", "mandate_to_verify", "command_missing"}

func IsReviewKind(kind string) bool {
	return slices.Contains(ReviewKinds, kind)
}

func ReviewDismissalActive(installed, dismissedVersion string) bool {
	if _, ok := VersionKeyOf(installed); !ok {
		normInstalled := NormalizeVersion(installed)
		normDismissed := NormalizeVersion(dismissedVersion)
		return normInstalled != "" && normInstalled == normDismissed
	}
	if _, ok := VersionKeyOf(dismissedVersion); !ok {
		return false
	}
	return !IsNewerVersion(installed, dismissedVersion)
}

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
	return WelcomeReviewListFiltered(tr, facts, "", nil)
}

func WelcomeReviewListFiltered(tr *Translator, facts ReviewFacts, installed string, dismissed map[string]string) []Value {
	prog := tr.progOrDefault()
	items := []Value{}
	if facts.FollowToConfirm > 0 && !reviewDismissed(installed, dismissed, "follow_to_confirm") {
		items = append(items, reviewCountItem(tr, prog, "follow_to_confirm", facts.FollowToConfirm,
			prog+" follow list", "accueil.revue.suivi"))
	}
	if facts.MailFieldsMissing > 0 && !reviewDismissed(installed, dismissed, "mail_fields_missing") {
		items = append(items, reviewCountItem(tr, prog, "mail_fields_missing", facts.MailFieldsMissing,
			prog+" message refetch-mail-fields --count", "accueil.revue.mails"))
	}
	if len(facts.MandatesToVerify) > 0 && !reviewDismissed(installed, dismissed, "mandate_to_verify") {
		items = append(items, reviewMandatesItem(tr, prog, facts.MandatesToVerify, prog+" mandate list"))
	}
	if !reviewDismissed(installed, dismissed, "command_missing") {
		for _, missing := range facts.MissingCommands {
			items = append(items, reviewMissingItem(tr, prog, missing))
		}
	}
	return items
}

func ReviewCommandVisible(keyed bool, role string, class CommandClass) bool {
	return !keyed || RoleAllows(role, class)
}

func reviewDismissed(installed string, dismissed map[string]string, kind string) bool {
	if len(dismissed) == 0 {
		return false
	}
	ver, ok := dismissed[kind]
	return ok && ReviewDismissalActive(installed, ver)
}

func reviewIgnoreCommand(prog, kind string) string {
	return prog + " review ignore " + kind
}

func reviewText(tr *Translator, prog, kind, command, text string) string {
	return *tr.Advise(&text, "`"+command+"`", "`"+reviewIgnoreCommand(prog, kind)+"`")
}

func reviewCountItem(tr *Translator, prog, kind string, n int, command, key string) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "kind", Value: StringValue(kind)},
		Field{Key: "count", Value: IntValue(int64(n))},
		Field{Key: "command", Value: StringValue(command)},
		Field{Key: "ignorer", Value: StringValue(reviewIgnoreCommand(prog, kind))}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "text", Value: StringValue(reviewText(tr, prog, kind, command, tr.T(key,
			IntParam("n", int64(n)), StringParam("commande", command))))},
	))
}

func reviewMandatesItem(tr *Translator, prog string, ids []int64, command string) Value {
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
		Field{Key: "ignorer", Value: StringValue(reviewIgnoreCommand(prog, "mandate_to_verify"))}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "text", Value: StringValue(reviewText(tr, prog, "mandate_to_verify", command, tr.T("accueil.revue.mandats",
			IntParam("n", int64(len(ids))), StringParam("ids", strings.Join(refs, ", ")),
			StringParam("commande", command))))},
	))
}

func reviewMissingItem(tr *Translator, prog string, missing ReviewCommand) Value {
	return ObjectValue(NewOrderedObject(
		Field{Key: "kind", Value: StringValue("command_missing")},
		Field{Key: "setting", Value: StringValue(missing.Setting)},
		Field{Key: "program", Value: StringValue(missing.Program)},
		Field{Key: "ignorer", Value: StringValue(reviewIgnoreCommand(prog, "command_missing"))}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "text", Value: StringValue(tr.T("accueil.revue.commande",
			StringParam("reglage", missing.Setting), StringParam("programme", missing.Program)))},
	))
}
