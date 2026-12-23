// The `visum help mcp` page: how to plug Visum into an MCP client, and which tools it serves. The tool list is the
// one `visum mcp` registers (mcpToolSpecs), so the page cannot name a tool the server does not have.
package main

import (
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// mcpClientConfigExample is a client configuration for a stdio MCP client; the paths are samples.
const mcpClientConfigExample = `{
  "mcpServers": {
    "visum": {
      "command": "visum",
      "args": ["mcp"],
      "env": {
        "ASSISTANT_DB": "/path/to/assistant.db",
        "ASSISTANT_CONF": "/path/to/assistant.ini",
        "VISUM_CLIENT_KEY": "vk_<key shown by client-key create>"
      }
    }
  }
}`

// mcpHelpItems are the items after the configuration block (`help.mcp.item.<n>`).
const mcpHelpItems = 3

// renderMCPHelp is the page of the MCP server.
func renderMCPHelp(tr *core.Translator) string {
	var b strings.Builder
	b.WriteString(helpFill(tr, helpRaw(tr, "help.mcp.title")) + "\n\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.mcp.intro"))
	b.WriteString("\n" + helpRaw(tr, "help.mcp.config_title") + "\n\n")
	helpCode(&b, "  ", strings.Split(mcpClientConfigExample, "\n")...)
	b.WriteString("\n")
	for i := 1; i <= mcpHelpItems; i++ {
		helpParagraph(&b, tr, "  ", "- "+helpRaw(tr, "help.mcp.item."+strconv.Itoa(i)))
	}
	b.WriteString("\n" + helpRaw(tr, "help.mcp.tools_title") + "\n\n")
	specs := mcpToolSpecs(mcpListing{})
	names := make([]string, len(specs))
	for i, spec := range specs {
		names[i] = spec.name
	}
	width := columnWidth(names)
	for _, spec := range specs {
		printArgLine(&b, spec.name, helpFill(tr, "{prog} "+strings.Join(spec.command, " ")), width)
	}
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.mcp.all_tools"))
	b.WriteString("\n")
	helpParagraph(&b, tr, "", helpRaw(tr, "help.mcp.cli_only"))
	return b.String()
}
