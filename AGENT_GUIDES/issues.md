# Issues: Writing One, Taking One

Bugs, features, and tasks are tracked in [GitHub Issues](https://github.com/human-in-command/visum/issues), following the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md) and [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md). What follows an issue (branch, pull request, CI) is in [workflow](workflow.md).

## Writing an issue

- `Who raised this?`: who noticed it first, a person or an agent, never a name. In doubt, `An agent`.
- Separate what was asked from your own idea, and what you reproduced from what you suppose.
- If the change alters the product's logic, say so in one line, and whether the maintainer accepted it.
- Before creating or editing any public GitHub issue, check the exact title and body with `tools/leak_gate.py text` (see [Leak Gate](workflow.md#leak-gate)).
- Issues hold confirmed bugs and the topics the owner has accepted, nothing else. Ideas from the community go to [Discussions → Ideas](https://github.com/human-in-command/visum/discussions/categories/ideas); ideas from maintainers and agents are put to the owner first, outside GitHub, and only an accepted one becomes an issue.
- A new issue reproduces the `###` headings of one of the organization's forms (`human-in-command/.github`: Bug report, Feature or task, Epic), including from the CLI. The `issue-template` workflow checks opened and edited issues: one that does not conform stays open, with the `incomplete` label and a comment listing what to add; both go away once it is complete. An issue opened since 1 January 2027, 18:00 UTC, starts with `### Summary` (what happens, for whom, what changes) and `### Does it change a screen?`: a picture when it does, a code block when it does not, or a line `No image:` / `No example:` with the reason. The `issue-gate` workflow refuses a maintainers' pull request while the issue it closes is incomplete. Bots and epics are exempt; tasks and studies follow the Feature form.
- Every issue belongs on the [Visum project](https://github.com/orgs/human-in-command/projects/3). Nothing is added to it automatically: from the CLI, pass the project explicitly (`gh issue create --project Visum …`). Closing an issue moves it to *Done* on its own.
- A study carries the `study` label: it measures and reports, and opens no branch and no pull request until the owner decides.
- **Contributor labels (`good first issue` / `help wanted`)**: do not manufacture artificial starter tasks, and fix right away what maintainers can handle immediately. When a simple issue is deferred to the backlog, offer it to contributors at creation time:
  - `good first issue`: deferred issues of level `level:basic` or `level:standard`.
  - `help wanted`: deferred issues above that: `level:advanced`, `level:expert`, a whole epic. The issue asks for the plan to be discussed there before a large pull request.
  - No contributor label: urgent items; security and vulnerabilities, access control, outbound guardrails (approvals and pre-flight included) and sensitive data; a breaking change kept for the next major version; a command or JSON contract that is not settled yet.
  - Remove the label as soon as an external pull request exists for the issue, and put it back if that pull request is abandoned.
  - Every labeled issue must be self-contained: state the problem, the exact files to look at, the expected result, and how to verify it.

## Taking an issue

- Never close, delay or trust an issue because of its origin alone.
- First confirm that the problem or the need still exists in the current code. If it does not, say so in the issue, with what you saw.
- Raised by an agent: the finding may be right, but nobody may have confirmed that the need is real.
- Raised by a person: the need is real, but the cause and the solution written around it may be the author's guess.
- A small fix that restores the documented behavior needs no question.
- If the change alters the product's logic or what users see, and nothing says the maintainer accepted it, ask whoever gave you the task, or in the issue: what changes, and what you recommend. Until you have an answer, leave that part out and say so in the pull request.
- Before starting work on an issue, verify that nobody is assigned to it and no open pull request addresses it, then assign it to the repository maintainer account (`gh issue edit <n> --add-assignee @me`).
- Unassign it if work stops. When multiple internal agent sessions share the maintainer account, the project owner tracks which session owns each assigned issue.
- Never work on an issue assigned to an external contributor.
- Before taking back an issue with a contributor label internally, verify that no external contributor has opened a pull request or volunteered to work on it, then remove the label. If someone is working on it, leave it to them.
