package loop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/paths"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/proof"
)

// refitStoredBody re-checks the body GitHub stored for PR number, its
// attachment links rewritten to upload URLs. When those grew it past
// delivery.MaxPRBodyBytes, more than the renderer allowed for, it renders
// the body again for the growth measured and edits the PR with it. It
// returns a result, and true, only when that fails; a body it cannot read
// is left as GitHub took it.
func (d *deliveryEffects) refitStoredBody(ctx context.Context, payload reducer.PublishPRPayload, number int, rendered string, attachments []github.Attachment) (EffectResult, bool) {
	stored, err := d.github.PRBody(ctx, number)
	if err != nil || len(stored) <= delivery.MaxPRBodyBytes {
		return EffectResult{}, false
	}
	body, _, err := d.renderBody(payload, len(stored)-len(rendered))
	if errors.Is(err, delivery.ErrPRBodyTooLong) {
		return effectFailedForGood(err), true
	}
	if err != nil {
		return effectFailed(err), true
	}
	bodyFile, err := d.writeBody(payload.OrderID, body.Markdown)
	if err != nil {
		return effectFailed(err), true
	}
	if err := d.github.EditPR(ctx, number, bodyFile, attachments); err != nil {
		return effectFailed(fmt.Errorf("edit PR #%d to fit its upload links: %w", number, err)), true
	}
	return EffectResult{}, false
}

// renderBody renders the PR body from the order's proof manifest, its docs
// and quality markdown, and the project's pr-body.md template, if any. A
// note cut to fit GitHub's limit names its file in the proof directory and
// the order's page in the web UI. linkGrowth is the growth its upload links
// were measured to add; 0 estimates it.
func (d *deliveryEffects) renderBody(payload reducer.PublishPRPayload, linkGrowth int) (delivery.PRBody, proof.Manifest, error) {
	dir, err := d.layout.ProofState(payload.OrderID)
	if err != nil {
		return delivery.PRBody{}, proof.Manifest{}, err
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return delivery.PRBody{}, proof.Manifest{}, err
	}
	tmpl, err := readOptional(filepath.Join(filepath.Dir(d.layout.ProofFlows), delivery.PRBodyTemplateFile))
	if err != nil {
		return delivery.PRBody{}, proof.Manifest{}, fmt.Errorf("read PR body template: %w", err)
	}
	texts := map[string]string{}
	for _, item := range manifest.Items {
		if item.Kind != proof.KindDocs && item.Kind != proof.KindQuality {
			continue
		}
		if text, ok := readProofText(dir, item.File); ok {
			texts[item.ID] = text
		}
	}
	body, err := delivery.RenderPRBody(delivery.PRBodyInput{
		OrderID:     payload.OrderID,
		IssueKey:    payload.TrackerKey,
		Title:       payload.Title,
		Rationale:   payload.Rationale,
		Plan:        payload.Plan,
		Round:       payload.ReviewRound,
		Manifest:    manifest,
		StageStarts: payload.StageStarts,
		Texts:       texts,
		Template:    tmpl,
		NotesDir:    projectRelative(d.layout, dir),
		IssuePage:   d.issuePage(payload),
		LinkGrowth:  linkGrowth,
	})
	if err != nil {
		return delivery.PRBody{}, proof.Manifest{}, err
	}
	return body, manifest, nil
}

// projectRelative is path relative to the project, as the layout lays it
// out (.polaris/state/proof/<order>); path as it is when it lies outside.
func projectRelative(layout paths.Layout, path string) string {
	rel, err := filepath.Rel(filepath.Dir(layout.Root), path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return filepath.ToSlash(rel)
}

// issuePage is the order's page in the Polaris web UI, keyed by its
// tracker issue or else its ID, as the UI keys it; "" when the UI is off.
func (d *deliveryEffects) issuePage(payload reducer.PublishPRPayload) string {
	if d.uiPort <= 0 {
		return ""
	}
	key := strings.TrimSpace(payload.TrackerKey)
	if key == "" {
		key = strings.TrimSpace(payload.OrderID)
	}
	return fmt.Sprintf("http://localhost:%d/issues/%s", d.uiPort, url.PathEscape(key))
}
