// Drawn from the same object as the JSON answer, so a section added there shows here too (visum#924).
package main

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// Cuts a long text on the screen only: the JSON answer keeps it whole.
const screenTextMax = 160

func checkpointScreen(extras *store.CheckpointExtras, native nativeRead) []string {
	blocks := core.NewOrderedObject()
	appendCheckpointBlocks(&blocks, extras, native)
	fields := slices.Clone(blocks.Fields())
	slices.SortStableFunc(fields, func(a, b core.Field) int {
		return boolRank(a.Key != "comptes_rendus_envois_auto") - boolRank(b.Key != "comptes_rendus_envois_auto") //nolint:misspell // internal key
	})
	lines := []string{}
	for _, field := range fields {
		public := core.Translate(core.ObjectValue(core.NewOrderedObject(field)), native.rt.tr).Object.Fields()[0]
		switch {
		case emptyScreenValue(public.Value):
		case public.Value.Kind == core.ValueObject || public.Value.Kind == core.ValueList:
			lines = append(lines, "── "+public.Key)
			lines = append(lines, screenBlock(public.Value, "   ")...)
		default:
			lines = append(lines, "── "+public.Key+": "+screenLeaf(public.Value))
		}
	}
	return lines
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func emptyScreenValue(v core.Value) bool {
	switch v.Kind {
	case core.ValueNull:
		return true
	case core.ValueString:
		return v.Text == ""
	case core.ValueList:
		return len(v.List) == 0
	case core.ValueObject:
		return v.Object.Len() == 0
	case core.ValueBool, core.ValueInt, core.ValueFloat:
		return false
	}
	return false
}

func screenBlock(v core.Value, pad string) []string {
	lines := []string{}
	if v.Kind == core.ValueList {
		for _, item := range v.List {
			if item.Kind != core.ValueObject {
				lines = append(lines, pad+"- "+screenLeaf(item))
				continue
			}
			plain, nested := screenFields(item)
			lines = append(lines, pad+"- "+strings.Join(plain, " · "))
			for _, field := range nested {
				lines = append(lines, pad+"  "+field.Key+":")
				lines = append(lines, screenBlock(field.Value, pad+"    ")...)
			}
		}
		return lines
	}
	plain, nested := screenFields(v)
	for _, text := range plain {
		lines = append(lines, pad+text)
	}
	for _, field := range nested {
		lines = append(lines, pad+field.Key+":")
		lines = append(lines, screenBlock(field.Value, pad+"  ")...)
	}
	return lines
}

func screenFields(v core.Value) (plain []string, nested []core.Field) {
	for _, field := range v.Object.Fields() {
		switch {
		case emptyScreenValue(field.Value):
		case field.Value.Kind == core.ValueList || field.Value.Kind == core.ValueObject:
			nested = append(nested, field)
		default:
			plain = append(plain, field.Key+": "+screenLeaf(field.Value))
		}
	}
	return plain, nested
}

func screenLeaf(v core.Value) string {
	text := strings.Join(strings.Fields(core.RenderText(v, core.DefaultLanguage)), " ")
	if runes := []rune(text); len(runes) > screenTextMax {
		return string(runes[:screenTextMax-1]) + "…"
	}
	return text
}
