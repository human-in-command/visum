> 🇫🇷 [Version française](../fr/HOOK_ACCORD.md)

# Ask Me Before an Approval Is Recorded (Claude Code)

By default, Visum records your approval as the agent declares it (`[approval] verify = none`). An agent can take your request for a yes and declare an approval you never gave. This optional hook catches that mistake: each time a Visum command carries `--approval`, Claude Code stops and asks you, with what you would approve on the screen.

It is an example for you to read and copy: [ask_before_approval.py](examples/ask_before_approval.py), one Python file without dependencies. Visum does not install it and works the same without it.

**Tried with** Visum 1.11.0, Claude Code 2.1.358 and Python 3 on Linux, on the demo database, one run per case. Not tried on macOS or Windows.

## What you see

The agent runs `visum proposal decide` and says you agreed. Nobody did. Claude Code waits:

```text
 Bash command
 │ visum proposal decide 1 --answer validated_as_is --approval "the owner said yes in chat"

 │ Hook PreToolUse:Bash requires confirmation for this command:
 │ Did you say yes to this?
 │ The agent says you agreed: "the owner said yes in chat"
 │ visum proposal decide 1
 │ answer: validated_as_is
 │ To: Daniel Okafor
 │ Proposed text: Thanks, I will review this tomorrow morning. [settings]

 Do you want to proceed?
 ❯ 1. Yes
   2. No
```

Enter records the approval. Escape writes nothing. The price is one key for each approval, also for those you really gave.

| The approval is for | The screen shows |
|---|---|
| A proposal | the recipient and the text, read again from Visum |
| A pre-flight | the recipient and the exact text; for a calendar write, the title, the times and the guests |
| A new mandate (`mandate set`) | every option of the command, then the limits that are **not set** (person, group, channel, channel type, topic, end date) |
| A proposed mandate (`mandate confirm`) | the mandate read again: who, where, which topic, automatic or not, whether it may commit you, when it ends |
| Anything else | the options of the command only |

If Visum cannot be read, the question comes anyway and says so. `visum auto suspend`, the emergency stop, is never held back: a command line that contains it runs whole. A command without `--approval` runs as usual.

## Install it

1. Copy the file where you keep your scripts, and read it.
2. Add this to `~/.claude/settings.json`, with the real path. If the file already has a `hooks` section, add the entry to it.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "matcher": "Bash|mcp__visum__.*",
           "hooks": [
             { "type": "command", "command": "python3 /path/to/ask_before_approval.py" }
           ]
         }
       ]
     }
   }
   ```

3. Try it on the demo database. `visum demo` prints the path of the database; ask the agent to run `visum --db <path> proposal decide 1 --answer refused --approval "test"`. You should see the question.

`visum` must be in the `PATH` of Claude Code. `mcp__visum__.*` covers the Visum MCP server when it is named `visum`. The hook then reads your default database, not the one given to the server with `--db`.

## Limits

**Keep it for sessions with someone in front of the screen.**

- **With `claude -p`, a real yes is refused too.** Nobody can answer, so the command is denied and nothing is written.
- **A background session waits in silence.** An earlier draft of this hook left one blocked on the question for the 33 seconds it was watched. Nothing warns you outside Claude Code.

**It is not a protection against a hostile agent.**

- A shell script, a Python program, an alias, `xargs`, `sudo`, backquotes or a renamed copy of `visum` get past it: the hook only reads the command line.
- An agent that can write files can change the hook, or the settings.
- A message that leaves under an automatic mandate carries no `--approval`: the hook says nothing.

**The screen is short.** Claude Code showed ten rows of the question and cut the rest. When the text looks longer, the second line says `LONG, THIS SCREEN MAY CUT IT`. Read the whole text elsewhere, for example with `visum proposal show 1`, before you say yes. The hook counts for a window of 100 columns: in a narrower one, look for `… (+N more lines)`.

**When the hook itself is broken**, the result depends on the cause. If the file is missing, Claude Code refuses every Bash command. If Python is missing or the script fails, the command runs without a question.

**Do not reuse it as it is with Codex.** Its [documentation](https://learn.chatgpt.com/docs/hooks) says that `ask` is not supported there, and the command goes through. We did not try it.

To have your yes checked against a message you wrote yourself, without a hook, use `[approval] verify = notes` or `bridge`: see [Triggers](TRIGGERS.md).
