package agentsd

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/agentloops-dev/agent-loops/Go/internal/agentsd/mcpcatalog"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A folder's connector that waits for approval is in Needs You (#5717), on every client
// and for a folder on any machine: its summary carries it, as a waiting workflow's does.
// Approve is mcp/approve; Deny keeps the entry's digest in mcp-approvals.json's "denied",
// so it stays off and out of the list until its entry in .agents/mcp.json changes again.

// connectorApprovals is a folder's waiting connectors as Needs You lists them, in the
// file's order.
func (d *Daemon) connectorApprovals(folder string) []wire.Approval {
	out := d.projectConnectorApprovals(folder)
	entries, problem := readMCPFile(mcpcatalog.FolderFile(folder))
	if problem != "" || len(entries) == 0 {
		return out
	}
	d.mcpMu.Lock()
	approved, _, _ := d.mcpApprovalsLocked()
	denied := d.mcpDeniedLocked()
	d.mcpMu.Unlock()
	for _, e := range entries {
		key, digest := mcpApprovalKey(folder, e.name), entryDigest(e.raw)
		stored, had := approved[key]
		if (approved != nil && stored == digest) || denied[key] == digest {
			continue
		}
		line := "New with the last pull"
		if had {
			line = "Changed since you approved it"
		}
		out = append(out, wire.Approval{Kind: wire.ApprovalKindMcpServer, Key: e.name, Title: e.name, Digest: &digest,
			Line: line, Actions: []wire.ApprovalAction{wire.ApprovalActionApprove, wire.ApprovalActionDeny}})
	}
	return out
}

// mcpDeniedLocked is mcp-approvals.json's "denied": a folder's entry and the digest denied.
func (d *Daemon) mcpDeniedLocked() map[string]string {
	return d.mcpPartLocked("denied")
}

// readConnectorApproval is the entry that waits, as approvals/read shows it.
func (d *Daemon) readConnectorApproval(folder, name string) (wire.GuardedChangeReading, error) {
	if name, ok := strings.CutPrefix(name, projectMCPApprovalPrefix); ok {
		return d.readProjectConnectorApproval(folder, name)
	}
	if own, ok := strings.CutPrefix(name, personalApprovalKey); ok {
		e, err := d.personalEntry(own)
		if err != nil {
			return wire.GuardedChangeReading{}, err
		}
		return entryReading("~/.agents/mcp.json", &e), nil
	}
	if _, ok := d.summaryFor(folder); !ok {
		return wire.GuardedChangeReading{}, noSuchFolder(folder + " is not a folder.")
	}
	entries, problem := readMCPFile(mcpcatalog.FolderFile(folder))
	if problem != "" {
		return wire.GuardedChangeReading{}, mcpRefusal(mcpcatalog.Unreadable(mcpcatalog.FolderFile(folder)))
	}
	for _, e := range entries {
		if e.name == name {
			return entryReading(".agents/mcp.json", &e), nil
		}
	}
	return wire.GuardedChangeReading{}, Invalid("%s is not in this folder's .agents/mcp.json any more.", name)
}

// entryReading is a whole entry to read before it is approved: its keys sorted, or as it is
// written when it repeats a field, no line left out, and a character that does not show written as its escape.
func entryReading(path string, e *mcpEntry) wire.GuardedChangeReading {
	digest, current := entryDigest(e.raw), canonicalEntry(e.raw)
	if !plainEntry(e.raw) {
		current = string(e.raw)
	}
	var indented bytes.Buffer
	if json.Indent(&indented, []byte(current), "", "  ") == nil {
		current = indented.String()
	}
	var shown strings.Builder
	for _, r := range current {
		if r == '\n' || unicode.IsPrint(r) {
			shown.WriteRune(r)
		} else {
			shown.WriteString(strings.Trim(strconv.QuoteToASCII(string(r)), `"`))
		}
	}
	current = shown.String()
	lines := []wire.GuardedDiffLine{}
	for text := range strings.SplitSeq(current, "\n") {
		lines = append(lines, wire.GuardedDiffLine{Kind: wire.GuardedDiffLineKindAdded, Text: text})
	}
	return wire.GuardedChangeReading{Path: path, Digest: &digest, Current: &current, Lines: lines}
}

// answerConnector is approvals/answer for a waiting connector.
func (d *Daemon) answerConnector(ctx context.Context, folder, name string, digest *string, approve bool) (wire.FolderSummary, error) {
	if digest == nil {
		return wire.FolderSummary{}, Invalid("Say which version you were shown.")
	}
	if _, ok := d.summaryFor(folder); !ok {
		return wire.FolderSummary{}, noSuchFolder(folder + " is not a folder.")
	}
	if name, ok := strings.CutPrefix(name, projectMCPApprovalPrefix); ok {
		return d.answerProjectConnector(folder, name, *digest, approve)
	}
	if own, ok := strings.CutPrefix(name, personalApprovalKey); ok {
		if err := d.answerPersonalConnector(ctx, own, *digest, approve); err != nil {
			return wire.FolderSummary{}, err
		}
		s, _ := d.summaryFor(folder)
		return s, nil
	}
	if approve {
		if _, err := d.mcpApprove(ctx, wire.MCPApproveRequest{Destination: wire.SkillDestination{
			Kind: wire.SkillDestinationKindFolder, Folder: &folder}, Name: name, Digest: *digest}); err != nil {
			return wire.FolderSummary{}, err
		}
		// mcp/approve has sent the folder's summary already.
		s, _ := d.summaryFor(folder)
		return s, nil
	}
	if err := d.denyConnector(folder, name, *digest); err != nil {
		return wire.FolderSummary{}, err
	}
	return d.sendFolder(folder)
}

// denyConnector keeps the shown entry off until it changes again.
func (d *Daemon) denyConnector(folder, name, digest string) error {
	var raw json.RawMessage
	entries, _ := readMCPFile(mcpcatalog.FolderFile(folder))
	for _, e := range entries {
		if e.name == name {
			raw = e.raw
		}
	}
	if raw == nil || entryDigest(raw) != digest {
		return mcpRefusal(mcpcatalog.StaleDigest())
	}
	if err := d.keepDenied(mcpApprovalKey(folder, name), digest); err != nil {
		return err
	}
	log.Printf("mcp: deny %s in %s", name, filepath.Base(folder))
	return nil
}

// keepDenied keeps the denial of one entry's digest.
func (d *Daemon) keepDenied(key, digest string) error {
	d.mcpMu.Lock()
	defer d.mcpMu.Unlock()
	d.mcpApprovalsLocked()
	if d.mcpApprovals == nil {
		// Unreadable or missing: begin a new file, as Approve does, so the map is there.
		if err := d.saveMCPApprovalsLocked(true); err != nil {
			return approvalNotKept(err)
		}
	}
	denied := d.mcpDeniedLocked()
	if err := keepApproval(denied, d.mcpGoneLocked(), "", key, digest); err != nil {
		return approvalNotKept(err)
	}
	d.mcpApprovals["denied"], _ = json.Marshal(denied)
	if err := d.saveMCPApprovalsLocked(true); err != nil {
		return approvalNotKept(err)
	}
	return nil
}
