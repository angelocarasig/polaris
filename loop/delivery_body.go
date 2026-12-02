package loop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // screenshot sizes
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/angelocarasig/polaris/delivery"
	"github.com/angelocarasig/polaris/github"
	"github.com/angelocarasig/polaris/internal/filex"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/proof"
)

// A PR body is published in three steps. Its media are uploaded first,
// through a staging body that references each file as markdown, the one
// form gh rewrites to an upload URL; the URLs are read back from the stored
// body. Then the commits the proof names are checked against the PR. Then
// the body is rendered with the uploads, the PR number and the commit
// links, and replaces the staging body. The rendered body has HTML tables
// gh would not rewrite, and commit links that need the PR's number, so it
// can only be written once the PR exists and its media are uploaded.

const (
	// stagingBodyFile is the staging body's name in the proof directory,
	// beside the media it references by bare name.
	stagingBodyFile = "pr-body.uploads.md"
	// uploadsFile caches each proof file's upload URL. Proof files never
	// change once registered, so an upload is reused on every publish.
	uploadsFile = "uploads.json"
	// maxAttachments is the most files gh uploads in one command.
	maxAttachments = 50
	// placeholderPR stands in for the PR's number when a body is sized
	// before the PR exists.
	placeholderPR = 99999
)

// proofBody is an order's proof, read for its PR body.
type proofBody struct {
	dir      string
	manifest proof.Manifest
	texts    map[string]string
	template string
	media    []delivery.MediaFile
}

// readProofBody reads the order's proof manifest, its docs and quality
// markdown, and the project's pr-body.md template, if any.
func (d *deliveryEffects) readProofBody(payload reducer.PublishPRPayload) (proofBody, error) {
	dir, err := d.layout.ProofState(payload.OrderID)
	if err != nil {
		return proofBody{}, err
	}
	manifest, err := proof.Read(dir)
	if err != nil {
		return proofBody{}, err
	}
	tmpl, err := readOptional(filepath.Join(filepath.Dir(d.layout.ProofFlows), delivery.PRBodyTemplateFile))
	if err != nil {
		return proofBody{}, fmt.Errorf("read PR body template: %w", err)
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
	return proofBody{
		dir: dir, manifest: manifest, texts: texts, template: tmpl,
		media: delivery.MediaFiles(manifest, payload.StageStarts),
	}, nil
}

// bodyInput is the render input for payload's PR body.
func (d *deliveryEffects) bodyInput(payload reducer.PublishPRPayload, p proofBody, number int, commits map[string]delivery.Commit, media map[string]delivery.Media) delivery.PRBodyInput {
	base := d.base
	if base == "" {
		base = "main"
	}
	return delivery.PRBodyInput{
		IssueKey:    payload.TrackerKey,
		Title:       payload.Title,
		IssueURL:    payload.TrackerURL,
		Rationale:   payload.Rationale,
		Plan:        payload.Plan,
		Manifest:    p.manifest,
		StageStarts: payload.StageStarts,
		Texts:       p.texts,
		Template:    p.template,
		Repo:        d.github.Repository(),
		PRNumber:    number,
		BaseBranch:  base,
		BaseSHA:     payload.BaseSHA,
		Commits:     commits,
		Media:       media,
	}
}

// checkBodyFits renders the body before anything is uploaded, with the
// longest links it can get: an upload URL of delivery.UploadLinkBytes for
// each media file, and every commit linked inside the PR. A body that
// cannot fit fails here, before the PR is touched.
func (d *deliveryEffects) checkBodyFits(payload reducer.PublishPRPayload, p proofBody) error {
	media := map[string]delivery.Media{}
	for _, f := range p.media {
		media[f.File] = delivery.Media{URL: "https://github.com/user-attachments/assets/" + strings.Repeat("0", delivery.UploadLinkBytes-43), Width: 1, Height: 2}
	}
	commits := map[string]delivery.Commit{}
	for _, sha := range delivery.ReferencedSHAs(p.manifest, payload.StageStarts, p.texts, payload.BaseSHA) {
		commits[sha] = delivery.Commit{SHA: strings.Repeat("0", 40), InPR: true}
	}
	_, err := delivery.RenderPRBody(d.bodyInput(payload, p, placeholderPR, commits, media))
	return err
}

// uploadMedia uploads the proof media not uploaded before, in batches gh
// accepts, each through a staging body, and returns every media file's
// URL. With number 0 there is no PR yet: the first batch opens it as a
// draft, so nobody is asked to review a staging body. It returns the PR
// it published to.
func (d *deliveryEffects) uploadMedia(ctx context.Context, payload reducer.PublishPRPayload, p proofBody, number int) (map[string]string, github.PRRef, error) {
	ref := github.PRRef{Number: number}
	urls := readUploads(p.dir)
	var pending []delivery.MediaFile
	for _, f := range p.media {
		if urls[f.File] == "" {
			pending = append(pending, f)
		}
	}
	for start := 0; start < len(pending) || ref.Number == 0; start += maxAttachments {
		batch := pending[start:min(start+maxAttachments, len(pending))]
		bodyFile, err := writeStagingBody(p.dir, batch)
		if err != nil {
			return nil, ref, err
		}
		attachments := make([]github.Attachment, 0, len(batch))
		for _, f := range batch {
			attachments = append(attachments, github.Attachment{Path: filepath.Join(p.dir, f.File), Alt: f.Title})
		}
		if ref.Number == 0 {
			created, err := d.github.CreatePR(ctx, github.CreatePRInput{
				Branch:      payload.Branch,
				Title:       prTitle(payload.TrackerKey, payload.Title, payload.OrderID),
				BodyFile:    bodyFile,
				Attachments: attachments,
				Draft:       true,
			})
			if err != nil {
				// A PR created with failed uploads is found and edited on retry.
				return nil, ref, fmt.Errorf("create PR for %s: %w", payload.Branch, err)
			}
			ref = created
		} else if len(batch) > 0 {
			if err := d.github.EditPR(ctx, ref.Number, bodyFile, attachments); err != nil {
				return nil, ref, fmt.Errorf("upload proof media to PR #%d: %w", ref.Number, err)
			}
		}
		if len(batch) == 0 {
			break
		}
		stored, err := d.github.PRBody(ctx, ref.Number)
		if err != nil {
			return nil, ref, fmt.Errorf("read uploaded media links of PR #%d: %w", ref.Number, err)
		}
		names := make([]string, len(batch))
		for i, f := range batch {
			names[i] = f.File
		}
		links := delivery.UploadedLinks(stored, names)
		if len(links) != len(batch) {
			return nil, ref, fmt.Errorf("PR #%d holds %d upload links after uploading %d files", ref.Number, len(links), len(batch))
		}
		for i, link := range links {
			urls[batch[i].File] = link.URL
		}
		if err := writeUploads(p.dir, urls); err != nil {
			return nil, ref, err
		}
	}
	return urls, ref, nil
}

// writeStagingBody writes the body that uploads batch: each file as a
// markdown reference gh replaces with its upload URL.
func writeStagingBody(dir string, batch []delivery.MediaFile) (string, error) {
	var b strings.Builder
	b.WriteString("Polaris is publishing this pull request's description.\n\n")
	for _, f := range batch {
		fmt.Fprintf(&b, "![%s](%s)\n\n", f.File, f.File)
	}
	b.WriteString(delivery.PRBodyMarker + "\n")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create proof dir: %w", err)
	}
	path := filepath.Join(dir, stagingBodyFile)
	if err := filex.WriteFileAtomic(path, []byte(b.String())); err != nil {
		return "", fmt.Errorf("write staging PR body: %w", err)
	}
	return path, nil
}

// readUploads reads the upload cache; a missing or unreadable one is
// empty, and its files are uploaded again.
func readUploads(dir string) map[string]string {
	urls := map[string]string{}
	data, err := os.ReadFile(filepath.Join(dir, proofDerivedDir, uploadsFile))
	if err == nil {
		_ = json.Unmarshal(data, &urls)
	}
	return urls
}

func writeUploads(dir string, urls map[string]string) error {
	data, err := json.MarshalIndent(urls, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, proofDerivedDir, uploadsFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create proof cache dir: %w", err)
	}
	if err := filex.WriteFileAtomic(path, append(data, '\n')); err != nil {
		return fmt.Errorf("write upload cache: %w", err)
	}
	return nil
}

// bodyMedia pairs each media file's upload URL with its pixel size.
func bodyMedia(dir string, files []delivery.MediaFile, urls map[string]string) map[string]delivery.Media {
	media := make(map[string]delivery.Media, len(files))
	for _, f := range files {
		m := delivery.Media{URL: urls[f.File]}
		m.Width, m.Height = imageSize(filepath.Join(dir, f.File))
		media[f.File] = m
	}
	return media
}

// imageSize is a PNG or JPEG's size in pixels; 0, 0 for anything else.
func imageSize(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// bodyCommits finds which commits the proof names are in PR number and
// which on its base. A failed lookup links no commit rather than fail the
// publish.
func (d *deliveryEffects) bodyCommits(ctx context.Context, payload reducer.PublishPRPayload, p proofBody, number int) map[string]delivery.Commit {
	shas := delivery.ReferencedSHAs(p.manifest, payload.StageStarts, p.texts, payload.BaseSHA)
	if len(shas) == 0 {
		return nil
	}
	refs, err := d.github.CommitRefs(ctx, number, shas)
	if err != nil {
		return nil
	}
	commits := make(map[string]delivery.Commit, len(refs))
	for sha, ref := range refs {
		commits[sha] = delivery.Commit{SHA: ref.SHA, InPR: ref.InPR}
	}
	return commits
}

// proofLinks are the uploaded media, titled, for the workpad.
func proofLinks(files []delivery.MediaFile, urls map[string]string) *[]state.ProofLink {
	links := make([]state.ProofLink, 0, len(files))
	for _, f := range files {
		if url := urls[f.File]; url != "" {
			links = append(links, state.ProofLink{Title: f.Title, URL: url})
		}
	}
	return &links
}

// publishBody renders the final body for PR number and replaces the PR's
// body with it.
func (d *deliveryEffects) publishBody(ctx context.Context, payload reducer.PublishPRPayload, p proofBody, number int, urls map[string]string) EffectResult {
	in := d.bodyInput(payload, p, number, d.bodyCommits(ctx, payload, p, number), bodyMedia(p.dir, p.media, urls))
	markdown, err := delivery.RenderPRBody(in)
	if errors.Is(err, delivery.ErrPRBodyTooLong) {
		return effectFailedForGood(err)
	}
	if err != nil {
		return effectFailed(err)
	}
	bodyFile, err := d.writeBody(payload.OrderID, markdown)
	if err != nil {
		return effectFailed(err)
	}
	if err := d.github.EditPR(ctx, number, bodyFile, nil); err != nil {
		return effectFailed(fmt.Errorf("edit PR #%d: %w", number, err))
	}
	return EffectResult{}
}
