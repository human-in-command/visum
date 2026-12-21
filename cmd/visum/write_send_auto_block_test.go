// Pure unit tests of the send check for `auto_block_attachments` (#675). No SQLite database is opened.

package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSendAutoBlockAttachmentsRefusals(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	verified := core.ApprovalEvidence{Present: true, CheckStatus: core.ApprovalStatusVerified}
	validatedProp := core.ProposalDecision{Present: true, State: core.ProposalStateDecided}
	inlineArgs := []string{"pic=/tmp/pic.png"}
	inspected := []core.InspectedAttachment{{Name: "pic"}}

	cases := []struct {
		name     string
		blocked  bool
		autoWay  bool
		proposal core.ProposalDecision
		approval core.ApprovalEvidence
		inline   []string
		images   []core.InspectedAttachment
		wantCode string
	}{
		{
			name:    "default off allows automatic send with inline",
			blocked: false,
			autoWay: true,
			inline:  inlineArgs,
			images:  inspected,
		},
		{
			name:     "enabled refuses automatic send with inline arg",
			blocked:  true,
			autoWay:  true,
			inline:   inlineArgs,
			wantCode: core.CodeAutoAttachmentBlocked,
		},
		{
			name:     "enabled refuses automatic send with inspected image",
			blocked:  true,
			autoWay:  true,
			images:   inspected,
			wantCode: core.CodeAutoAttachmentBlocked,
		},
		{
			name:     "enabled allows validated proposal with inline",
			blocked:  true,
			autoWay:  true,
			proposal: validatedProp,
			approval: verified,
			inline:   inlineArgs,
			images:   inspected,
		},
		{
			name:    "enabled allows proposal mode with inline",
			blocked: true,
			autoWay: false,
			inline:  inlineArgs,
			images:  inspected,
		},
		{
			name:    "enabled allows automatic send without attachments",
			blocked: true,
			autoWay: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sendAutoBlockAttachmentsRefusals(tc.blocked, tc.autoWay, tc.proposal, tc.approval, "",
				tc.inline, tc.images, tr)
			if tc.wantCode == "" {
				if len(got) != 0 {
					t.Fatalf("expected no refusal, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Code != tc.wantCode {
				t.Fatalf("got %+v, want single refusal %q", got, tc.wantCode)
			}
		})
	}
}
