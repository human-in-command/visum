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

// mcpToolOrder is the order `visum mcp` lists its tools in: the reads, then the guarded writes. Which leaf each
// name stands for is in the command table.
func mcpToolOrder() []string {
	return []string{
		"welcome", "state", "to_handle", "brief", "wakeup_show", "message_show", "search", "mail_search",
		"agenda_list", "space_list", "follow_list",
		"propose", "preflight_open", "preflight_confirm", "send", "mail_reply", "mail_create", "mail_forward", "react",
		"agenda_reply", "agenda_create", "agenda_meeting", "agenda_modify", "agenda_delete", "agenda_block_remove",
		"auto_suspend", "follow_set", "follow_priority",
	}
}

// mcpToolSpecs is the tools exposed over MCP, in order.
func mcpToolSpecs() []mcpToolSpec {
	paths := map[string]string{}
	for _, leaf := range commandTable() {
		if leaf.mcp != "" {
			paths[leaf.mcp] = leaf.path
		}
	}
	specs := make([]mcpToolSpec, 0, len(paths))
	for _, name := range mcpToolOrder() {
		specs = append(specs, mcpToolSpec{name: name, command: strings.Fields(paths[name]), catalogueKey: paths[name]})
	}
	return specs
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

// leafCommandDecl returns the argument declaration of one leaf exposed over MCP.
func leafCommandDecl(catalogueKey string) (commandDecl, bool) {
	leaf, known := commandOf(catalogueKey)
	if !known || leaf.mcp == "" {
		return commandDecl{}, false
	}
	return leaf.declaration(), true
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
