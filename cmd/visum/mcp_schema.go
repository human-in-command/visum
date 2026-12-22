// Catalogue-driven MCP tool schema generation for `visum mcp` (#677): maps the 25 exposed Visum CLI
// commands (10 read, 9 non-agenda write, 6 guarded external agenda write verbs) to their `help_texts.json`
// entries and Go `commandDecl` argument declarations, producing deterministic JSON Schemas with English help
// descriptions and `additionalProperties: false`.

package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// mcpToolSpec binds one MCP tool name to its Visum CLI command words and `help_texts.json` key.
type mcpToolSpec struct {
	name         string
	command      []string
	catalogueKey string
}

// mcpToolSpecs returns the exact ordered list of Visum tools exposed over MCP:
// 11 read tools, 11 write tools, and the 6 guarded external agenda write verbs (`agenda_write` in #677).
func mcpToolSpecs() []mcpToolSpec {
	return []mcpToolSpec{
		// Read tools
		{name: "welcome", command: []string{"welcome"}, catalogueKey: "welcome"},
		{name: "state", command: []string{"state"}, catalogueKey: "state"},
		{name: "to_handle", command: []string{"to-handle"}, catalogueKey: "to-handle"},
		{name: "brief", command: []string{"brief"}, catalogueKey: "brief"},
		{name: "wakeup_show", command: []string{"wakeup", "show"}, catalogueKey: "wakeup show"},
		{name: "message_show", command: []string{"message", "show"}, catalogueKey: "message show"},
		{name: "search", command: []string{"search"}, catalogueKey: "search"},
		{name: "mail_search", command: []string{"mail", "search"}, catalogueKey: "mail search"},
		{name: "agenda_list", command: []string{"agenda", "list"}, catalogueKey: "agenda list"},
		{name: "space_list", command: []string{"space", "list"}, catalogueKey: "space list"},
		{name: "follow_list", command: []string{"follow", "list"}, catalogueKey: "follow list"},
		// Guarded write tools
		{name: "propose", command: []string{"propose"}, catalogueKey: "propose"},
		{name: "preflight_open", command: []string{"preflight", "open"}, catalogueKey: "preflight open"},
		{name: "preflight_confirm", command: []string{"preflight", "confirm"}, catalogueKey: "preflight confirm"},
		{name: "send", command: []string{"send"}, catalogueKey: "send"},
		{name: "mail_reply", command: []string{"mail", "reply"}, catalogueKey: "mail reply"},
		{name: "mail_create", command: []string{"mail", "create"}, catalogueKey: "mail create"},
		{name: "mail_forward", command: []string{"mail", "forward"}, catalogueKey: "mail forward"},
		{name: "react", command: []string{"react"}, catalogueKey: "react"},
		// Guarded external agenda writes (local agenda writes stay CLI-only in this batch)
		{name: "agenda_reply", command: []string{"agenda", "reply"}, catalogueKey: "agenda reply"},
		{name: "agenda_create", command: []string{"agenda", "create"}, catalogueKey: "agenda create"},
		{name: "agenda_meeting", command: []string{"agenda", "meeting"}, catalogueKey: "agenda meeting"},
		{name: "agenda_modify", command: []string{"agenda", "modify"}, catalogueKey: "agenda modify"},
		{name: "agenda_delete", command: []string{"agenda", "delete"}, catalogueKey: "agenda delete"},
		{name: "agenda_block_remove", command: []string{"agenda", "block", "remove"}, catalogueKey: "agenda block remove"},
		{name: "auto_suspend", command: []string{"auto", "suspend"}, catalogueKey: "auto suspend"},
		// Follow rules, gated by the owner's approval as on the command line
		{name: "follow_set", command: []string{"follow", "set"}, catalogueKey: "follow set"},
		{name: "follow_priority", command: []string{"follow", "priority"}, catalogueKey: "follow priority"},
	}
}

// mcpPropKind classifies one compiled MCP input property.
type mcpPropKind int

const (
	propBool mcpPropKind = iota
	propInt
	propString
	propStringArray
	propIntArray
)

// mcpCompiledProp describes one schema property and how it maps back to CLI tokens.
type mcpCompiledProp struct {
	name          string
	flag          string // "--limit" for options, "" for positionals
	kind          mcpPropKind
	choices       []string // English choices for enums
	required      bool
	optionalValue bool
	variadic      bool
	isPositional  bool
	description   string
}

// mcpCompiledTool holds a tool's compiled schema and parameter metadata ready for dispatch.
type mcpCompiledTool struct {
	spec        mcpToolSpec
	description string
	options     []mcpCompiledProp
	positionals []mcpCompiledProp
	byName      map[string]mcpCompiledProp
	inputSchema json.RawMessage
}

type jsonSchemaItems struct {
	Type string   `json:"type"`
	Enum []string `json:"enum,omitempty"`
}

type jsonSchemaProperty struct {
	Type        string           `json:"type"`
	Description string           `json:"description,omitempty"`
	Enum        []string         `json:"enum,omitempty"`
	Items       *jsonSchemaItems `json:"items,omitempty"`
}

type jsonSchemaObject struct {
	Type                 string                        `json:"type"`
	Properties           map[string]jsonSchemaProperty `json:"properties"`
	Required             []string                      `json:"required,omitempty"`
	AdditionalProperties bool                          `json:"additionalProperties"`
}

// toHandleCommandDecl mirrors the options accepted by `runToHandle` via `parseLeaf`.
func toHandleCommandDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--checkpoint", dest: "checkpoint", kind: optText},
			{flag: "--limit", dest: "limit", kind: optInt},
			{flag: "--all", dest: "all", kind: optFlag},
			{flag: "--why", dest: "why", kind: optVariadic},
			{flag: "--messages", dest: "messages", kind: optFlag},
			{flag: "--awaiting-reply", dest: "awaiting", kind: optFlag},
			{flag: "--since", dest: "since", kind: optText},
			{flag: "--space", dest: "space", kind: optText},
		},
	}
}

// briefCommandDecl mirrors the options declared inline by `runBrief`.
func briefCommandDecl() commandDecl {
	return commandDecl{
		options: []optDecl{
			{flag: "--about", dest: "propos", kind: optVariadic}, //nolint:misspell // internal dest name
			{flag: "--today", dest: "aujourdhui", kind: optFlag}, //nolint:misspell // internal dest name
			{flag: "--meeting", dest: "reunion", kind: optText},  //nolint:misspell // internal dest name
			{flag: "--message", dest: "message", kind: optText},
			{flag: "--person", dest: "personne", kind: optAppendText},   //nolint:misspell // internal dest name
			{flag: "--conversation", dest: "discussion", kind: optText}, //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText},             //nolint:misspell // internal dest name
			{flag: "--space", dest: "espace", kind: optText},            //nolint:misspell // internal dest name
			{flag: "--moment", dest: "moment", kind: optAppendChoice, choices: core.RuleMoments},
		},
	}
}

// leafCommandDecl returns the Go argument declaration for one catalogued leaf command.
func leafCommandDecl(catalogueKey string) (commandDecl, bool) {
	switch catalogueKey {
	case "welcome":
		return commandDecl{options: []optDecl{{flag: "--short", dest: "short", kind: optFlag}}}, true
	case "state", "space list":
		return commandDecl{}, true
	case "to-handle":
		return toHandleCommandDecl(), true
	case "brief":
		return briefCommandDecl(), true
	case "wakeup show":
		return wakeupShowDecl().decl, true
	case "message show":
		return messageGroupDecl().verbs["show"].decl, true
	case "search":
		return searchCommandDecl(), true
	case "mail search":
		return mailGroupDecl().verbs["search"].decl, true
	case "agenda list":
		return agendaGroupDecl().verbs["list"].decl, true
	case "propose":
		return proposeDecl().decl, true
	case "preflight open":
		return preflightOpenDecl().decl, true
	case "preflight confirm":
		return preflightConfirmDecl().decl, true
	case "send":
		return sendDecl().decl, true
	case "mail reply":
		return mailGroupDecl().verbs["reply"].decl, true
	case "mail create":
		return mailGroupDecl().verbs["create"].decl, true
	case "mail forward":
		return mailGroupDecl().verbs["forward"].decl, true
	case "react":
		return reactDecl().decl, true
	case "agenda reply":
		return agendaReplyDecl().decl, true
	case "agenda create":
		return agendaCreateDecl().decl, true
	case "agenda meeting":
		return agendaMeetingDecl().decl, true
	case "agenda modify":
		return agendaModifyDecl().decl, true
	case "agenda delete":
		return agendaDeleteDecl().decl, true
	case "agenda block remove":
		return agendaBlockRemoveDecl().decl, true
	case "auto suspend":
		return autoSuspendDecl().decl, true
	case "follow list":
		return followGroupDecl().verbs["list"].decl, true
	case "follow set":
		return followSetDecl().decl, true
	case "follow priority":
		return followPriorityDecl().decl, true
	default:
		return commandDecl{}, false
	}
}

// compileMCPTools builds schemas and parameter tables for all exposed MCP tools from the embedded
// catalogue and English help texts.
func compileMCPTools(cat *catalogue, tr *core.Translator) ([]mcpCompiledTool, error) {
	specs := mcpToolSpecs()
	compiled := make([]mcpCompiledTool, 0, len(specs))
	for _, spec := range specs {
		tool, err := compileMCPTool(spec, cat, tr)
		if err != nil {
			return nil, err
		}
		compiled = append(compiled, tool)
	}
	return compiled, nil
}

// compileMCPTool generates one tool's JSON Schema and compiled property map from its catalogue entry.
func compileMCPTool(spec mcpToolSpec, cat *catalogue, tr *core.Translator) (mcpCompiledTool, error) {
	entry, ok := cat.Commands[spec.catalogueKey]
	if !ok {
		return mcpCompiledTool{}, fmt.Errorf("missing catalogue entry for %q", spec.catalogueKey)
	}
	if entry.Kind != "leaf" {
		return mcpCompiledTool{}, fmt.Errorf("catalogue entry %q is %q, want leaf", spec.catalogueKey, entry.Kind)
	}
	decl, ok := leafCommandDecl(spec.catalogueKey)
	if !ok {
		return mcpCompiledTool{}, fmt.Errorf("missing command declaration for %q", spec.catalogueKey)
	}

	tool := mcpCompiledTool{
		spec:        spec,
		description: resolveHelpText(tr, entry.Description),
		byName:      make(map[string]mcpCompiledProp, len(entry.Options)+len(entry.Positionals)),
	}
	schema := jsonSchemaObject{
		Type:                 "object",
		Properties:           make(map[string]jsonSchemaProperty, len(entry.Options)+len(entry.Positionals)),
		AdditionalProperties: false,
	}

	for _, catOpt := range entry.Options {
		prop, keep := buildOptionProp(catOpt, decl.options, tr)
		if !keep {
			continue
		}
		tool.options = append(tool.options, prop)
		tool.byName[prop.name] = prop
		schema.Properties[prop.name] = schemaPropertyOf(prop)
		if prop.required {
			schema.Required = append(schema.Required, prop.name)
		}
	}
	for idx, catPos := range entry.Positionals {
		prop := buildPositionalProp(catPos, idx, decl.positionals, tr)
		tool.positionals = append(tool.positionals, prop)
		tool.byName[prop.name] = prop
		schema.Properties[prop.name] = schemaPropertyOf(prop)
		if prop.required {
			schema.Required = append(schema.Required, prop.name)
		}
	}

	raw, err := json.Marshal(schema)
	if err != nil {
		return mcpCompiledTool{}, fmt.Errorf("marshal schema for %s: %w", spec.name, err)
	}
	tool.inputSchema = raw
	return tool, nil
}

func longFlagOf(flags []string) string {
	for _, flag := range flags {
		if strings.HasPrefix(flag, "--") {
			return flag
		}
	}
	if len(flags) > 0 {
		return flags[0]
	}
	return ""
}

func findOptDecl(decls []optDecl, flag string) (optDecl, bool) {
	for _, d := range decls {
		if d.flag == flag {
			return d, true
		}
	}
	return optDecl{}, false
}

func englishChoiceList(choices []string) []string {
	if len(choices) == 0 {
		return nil
	}
	out := make([]string, len(choices))
	for i, c := range choices {
		out[i] = choiceEnglish(c)
	}
	return out
}

func buildOptionProp(catOpt catalogueOption, decls []optDecl, tr *core.Translator) (mcpCompiledProp, bool) {
	flag := longFlagOf(catOpt.Flags)
	name := strings.TrimPrefix(flag, "--")
	if name == "" || name == "db" || name == "socket" {
		return mcpCompiledProp{}, false
	}
	declOpt, found := findOptDecl(decls, flag)
	prop := mcpCompiledProp{
		name:          name,
		flag:          flag,
		kind:          propKindOfOption(catOpt, declOpt, found),
		required:      catOpt.Required || (found && declOpt.required),
		optionalValue: catOpt.OptionalValue,
		variadic:      catOpt.VariadicValue || (found && declOpt.kind == optVariadic),
		description:   resolveHelpText(tr, catOpt.Help),
	}
	if found && (declOpt.kind == optChoice || declOpt.kind == optAppendChoice) {
		prop.choices = englishChoiceList(declOpt.choices)
	}
	return prop, true
}

func propKindOfOption(catOpt catalogueOption, declOpt optDecl, found bool) mcpPropKind {
	if !found {
		switch {
		case catOpt.Metavar == "":
			return propBool
		case catOpt.VariadicValue && catOpt.Metavar == "ID":
			return propIntArray
		case catOpt.VariadicValue:
			return propStringArray
		default:
			return propString
		}
	}
	switch declOpt.kind {
	case optFlag:
		return propBool
	case optInt:
		return propInt
	case optText, optChoice:
		return propString
	case optAppendText, optAppendChoice:
		return propStringArray
	case optAppendInt:
		return propIntArray
	case optVariadic:
		if catOpt.Metavar == "ID" {
			return propIntArray
		}
		return propStringArray
	default:
		return propString
	}
}

func buildPositionalProp(catPos cataloguePositional, idx int, decls []posDecl, tr *core.Translator) mcpCompiledProp {
	var declPos posDecl
	found := idx < len(decls)
	if found {
		declPos = decls[idx]
	}
	variadic := catPos.Variadic || (found && declPos.variadic)
	isInt := found && declPos.isInt
	kind := propString
	switch {
	case variadic && isInt:
		kind = propIntArray
	case variadic:
		kind = propStringArray
	case isInt:
		kind = propInt
	}
	var choices []string
	if found && len(declPos.choices) > 0 {
		choices = englishChoiceList(declPos.choices)
	}
	return mcpCompiledProp{
		name:         catPos.Name,
		kind:         kind,
		choices:      choices,
		required:     catPos.Required || (found && declPos.required),
		variadic:     variadic,
		isPositional: true,
		description:  resolveHelpText(tr, catPos.Help),
	}
}

func schemaPropertyOf(prop mcpCompiledProp) jsonSchemaProperty {
	p := jsonSchemaProperty{Description: prop.description}
	switch prop.kind {
	case propBool:
		p.Type = "boolean"
	case propInt:
		p.Type = "integer"
	case propString:
		p.Type = "string"
		if len(prop.choices) > 0 {
			p.Enum = slices.Clone(prop.choices)
		}
	case propStringArray:
		p.Type = "array"
		p.Items = &jsonSchemaItems{Type: "string"}
		if len(prop.choices) > 0 {
			p.Items.Enum = slices.Clone(prop.choices)
		}
	case propIntArray:
		p.Type = "array"
		p.Items = &jsonSchemaItems{Type: "integer"}
	}
	return p
}
