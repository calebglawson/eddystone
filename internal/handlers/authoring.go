package handlers

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"eddystone/internal/authoring"
	"eddystone/internal/database"
	"eddystone/internal/library"

	"github.com/gin-gonic/gin"
)

const maxBookBytes = 200 << 20

func (h *Handler) booksEnabled(c *gin.Context) bool {
	if !h.BooksEnabled {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": authoring.InstallHint})
		return false
	}
	return true
}

func (h *Handler) listBooks(c *gin.Context) {
	books, err := h.Store.Books(c)
	if err != nil {
		fail(c, err)
		return
	}
	jobs, err := h.Store.DraftJobs(c)
	if err != nil {
		fail(c, err)
		return
	}
	resp := BooksState{Enabled: h.BooksEnabled, BatchPages: authoring.BatchPages, Books: books, Jobs: jobs}
	if !h.BooksEnabled {
		resp.Hint = authoring.InstallHint
	}
	c.JSON(http.StatusOK, resp)
}

func (h *Handler) createBook(c *gin.Context) {
	if !h.booksEnabled(c) {
		return
	}
	title, author := strings.TrimSpace(c.PostForm("title")), strings.TrimSpace(c.PostForm("author"))
	if title == "" || author == "" {
		badRequest(c, "title and author are required")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		badRequest(c, "a PDF file is required")
		return
	}
	if fh.Size > maxBookBytes {
		badRequest(c, "PDF is larger than 200 MB")
		return
	}
	if err := os.MkdirAll(h.Drafter.BookDir, 0o750); err != nil {
		fail(c, err)
		return
	}
	// A unique name, so two uploads of the same file name can't overwrite each other.
	f, err := os.CreateTemp(h.Drafter.BookDir, "upload-*.tmp")
	if err != nil {
		fail(c, err)
		return
	}
	tmp := f.Name()
	defer os.Remove(tmp) //nolint:errcheck
	src, err := fh.Open()
	if err == nil {
		_, err = io.Copy(f, src)
		_ = src.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fail(c, err)
		return
	}
	pages, err := authoring.PageCount(c, tmp)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	book, err := h.Store.CreateBook(c, title, author, fh.Filename, pages)
	if err != nil {
		fail(c, err)
		return
	}
	if err := os.Rename(tmp, h.Drafter.BookPath(book.ID)); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, book)
}

// deleteBook removes a book, its runs, its PDF and OCR cache. Drafts and
// approved skills made from it are kept. Refused while a run is waiting or
// drafting, since the worker may be reading the PDF.
func (h *Handler) deleteBook(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	jobs, err := h.Store.DraftJobs(c)
	if err != nil {
		fail(c, err)
		return
	}
	for _, j := range jobs {
		if j.BookID == id && j.Status == database.DraftJobStatusPending {
			c.JSON(http.StatusConflict, gin.H{"error": "this book is being drafted; remove it when drafting finishes"})
			return
		}
	}
	if err := h.Store.DeleteBook(c, id); err != nil {
		fail(c, err)
		return
	}
	path := h.Drafter.BookPath(id)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("book PDF not removed", "book", id, "err", err)
	}
	if err := os.RemoveAll(path + ".ocr"); err != nil {
		slog.Warn("book OCR cache not removed", "book", id, "err", err)
	}
	c.Status(http.StatusNoContent)
}

type pageRange struct {
	First  int    `json:"first_page"`
	Last   int    `json:"last_page"`
	Offset int    `json:"page_offset"`
	Focus  string `json:"focus"`
}

func (h *Handler) bookRange(c *gin.Context) (database.Book, pageRange, bool) {
	id, ok := idParam(c)
	if !ok {
		return database.Book{}, pageRange{}, false
	}
	var r pageRange
	if err := c.ShouldBindJSON(&r); err != nil {
		badRequest(c, err.Error())
		return database.Book{}, r, false
	}
	book, err := h.Store.Book(c, id)
	if err != nil {
		fail(c, err)
		return book, r, false
	}
	switch {
	case r.First < 1 || r.Last < r.First || r.Last > int(book.PageCount):
		badRequest(c, fmt.Sprintf("pages must be within 1-%d", book.PageCount))
		return book, r, false
	}
	return book, r, true
}

func (h *Handler) estimateBook(c *gin.Context) {
	if !h.booksEnabled(c) {
		return
	}
	book, r, ok := h.bookRange(c)
	if !ok {
		return
	}
	path := h.Drafter.BookPath(book.ID)
	// Read text layers only: OCR of a whole range is too slow for a request and runs while drafting.
	pages, scanned, err := authoring.ReadPages(c, path, r.First, r.Last, nil)
	if err != nil {
		fail(c, err)
		return
	}
	tokens := authoring.EstimateTokens(authoring.TagPages(pages, r.First, r.Offset))
	// Preview the first page with text: page 1 is often a blank or image-only cover.
	preview, previewPage := "", 0
	for i, p := range pages {
		if !authoring.Scanned(p) {
			preview, previewPage = p, r.First+i
			break
		}
	}
	if scanned > 0 && h.Drafter.OCR != nil {
		// Sample one scanned page (from a few pages in, past covers) to preview OCR and size the estimate.
		sample := min(r.First+min(10, len(pages)/2), r.Last)
		sp, _, err := authoring.ReadPages(c, path, sample, sample, h.Drafter.OCR)
		if err != nil {
			fail(c, err)
			return
		}
		tokens += scanned * authoring.EstimateTokens(sp[0])
		if preview == "" {
			preview, previewPage = sp[0], sample
		}
	}
	if rs := []rune(preview); len(rs) > 400 {
		preview = string(rs[:400]) + "…"
	}
	batches := len(authoring.Batches(r.First, r.Last, authoring.BatchPages))
	c.JSON(http.StatusOK, Estimate{Pages: len(pages), EstimatedTokens: tokens, Batches: batches, BatchPages: authoring.BatchPages, FirstPagePreview: preview, PreviewPage: previewPage, ScannedPages: scanned, OCR: h.Drafter.OCR != nil})
}

func (h *Handler) createDraftJob(c *gin.Context) {
	if !h.booksEnabled(c) {
		return
	}
	book, r, ok := h.bookRange(c)
	if !ok {
		return
	}
	job, err := h.Store.CreateDraftJob(c, book.ID, r.First, r.Last, r.Offset, strings.TrimSpace(r.Focus))
	if err != nil {
		fail(c, err)
		return
	}
	h.DraftWorker.Wake()
	c.JSON(http.StatusCreated, job)
}

func (h *Handler) retryDraftJob(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if _, err := h.Store.DraftJob(c, id); err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.SetDraftJobStatus(c, id, "pending", nil); err != nil {
		fail(c, err)
		return
	}
	h.DraftWorker.Wake()
	c.Status(http.StatusAccepted)
}

func (h *Handler) listDrafts(c *gin.Context) {
	rows, err := h.Store.Skills(c, "draft")
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

// saveDraft validates edited Markdown; the slug may change if it stays unique.
func (h *Handler) saveDraft(c *gin.Context) {
	var in struct {
		Markdown string `json:"markdown"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	row, err := h.Store.Skill(c, c.Param("slug"))
	if err != nil {
		fail(c, err)
		return
	}
	if row.Status != "draft" {
		badRequest(c, "only drafts can be edited here")
		return
	}
	sk, err := library.Validate(in.Markdown)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	if sk.Slug != row.Slug {
		if _, clash := h.Library.Get().Get(sk.Slug); clash {
			badRequest(c, fmt.Sprintf("slug %q is already in the library", sk.Slug))
			return
		}
		if _, err := h.Store.Skill(c, sk.Slug); err == nil {
			badRequest(c, fmt.Sprintf("slug %q is already used by another draft", sk.Slug))
			return
		}
	}
	if err := h.Store.UpdateSkill(c, row.Slug, sk.Slug, in.Markdown, "draft"); err != nil {
		fail(c, err)
		return
	}
	updated, err := h.Store.Skill(c, sk.Slug)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, updated)
}

func (h *Handler) approveDraft(c *gin.Context) {
	row, err := h.Store.Skill(c, c.Param("slug"))
	if err != nil {
		fail(c, err)
		return
	}
	if len(row.Replaces) > 0 {
		h.approveMerge(c, row)
		return
	}
	if h.Library.IsSeed(row.Slug) {
		badRequest(c, fmt.Sprintf("slug %q belongs to a built-in skill; rename the draft first", row.Slug))
		return
	}
	if err := h.Store.UpdateSkill(c, row.Slug, row.Slug, row.Markdown, "approved"); err != nil {
		fail(c, err)
		return
	}
	if err := h.Library.Reload(c); err != nil {
		_ = h.Store.UpdateSkill(c, row.Slug, row.Slug, row.Markdown, "draft")
		badRequest(c, "could not add to library: "+err.Error())
		return
	}
	sk, _ := h.Library.Get().Get(row.Slug)
	c.JSON(http.StatusOK, sk)
}

func (h *Handler) deleteDraft(c *gin.Context) {
	row, err := h.Store.Skill(c, c.Param("slug"))
	if err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.DeleteSkill(c, row.Slug); err != nil {
		fail(c, err)
		return
	}
	if row.Status == "draft" && len(row.Replaces) > 0 {
		if err := h.Store.ReopenMergeSuggestion(c, row.Replaces); err != nil {
			fail(c, err)
			return
		}
	}
	if row.Status == "approved" {
		if err := h.Library.Reload(c); err != nil {
			fail(c, err)
			return
		}
	}
	c.Status(http.StatusNoContent)
}

// skillMarkdown is a skill's source text, for downloading or editing.
func (h *Handler) skillMarkdown(c *gin.Context) {
	sk, ok := h.Library.Get().Get(c.Param("slug"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if c.Query("download") != "" {
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.md"`, sk.Slug))
	}
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(sk.Markdown))
}

// approveMerge approves a merged draft: the skills it replaces are retired as merged
// into it and their commitments move to it.
func (h *Handler) approveMerge(c *gin.Context, row database.SkillRow) {
	lib := h.Library.Get()
	replaced := database.RetiredText{}
	for _, slug := range row.Replaces {
		if sk, ok := lib.Get(slug); ok {
			replaced[slug] = sk.Markdown
		}
	}
	if err := h.Store.ApproveMerge(c, row.Slug, row.Replaces, replaced); err != nil {
		fail(c, err)
		return
	}
	if err := h.Library.Reload(c); err != nil {
		fail(c, err)
		return
	}
	sk, _ := h.Library.Get().Get(row.Slug)
	c.JSON(http.StatusOK, sk)
}

// editSkill saves new text for any skill in the library; for a built-in it is kept as an
// edit over the file, which restoreSkill undoes. The slug cannot change.
func (h *Handler) editSkill(c *gin.Context) {
	slug := c.Param("slug")
	if _, ok := h.Library.Get().Get(slug); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	var in struct {
		Markdown string `json:"markdown"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	sk, err := library.Validate(in.Markdown)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	if sk.Slug != slug {
		badRequest(c, "the slug can't change when editing")
		return
	}
	if h.putSkill(c, slug, in.Markdown, "approved", nil) {
		sk, _ := h.Library.Get().Get(slug)
		c.JSON(http.StatusOK, sk)
	}
}

// retireSkill removes a skill from the library but keeps its row, so commitments and
// notes that name it still resolve to a "removed" page.
func (h *Handler) retireSkill(c *gin.Context) {
	sk, ok := h.Library.Get().Get(c.Param("slug"))
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if h.putSkill(c, sk.Slug, sk.Markdown, "retired", nil) {
		c.Status(http.StatusNoContent)
	}
}

// restoreSkill drops the edit over a built-in skill, back to the shipped file.
func (h *Handler) restoreSkill(c *gin.Context) {
	slug := c.Param("slug")
	if !h.Library.IsSeed(slug) {
		badRequest(c, "only built-in skills can be restored")
		return
	}
	if err := h.Store.DeleteSkill(c, slug); err != nil {
		fail(c, err)
		return
	}
	if err := h.Library.Reload(c); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// putSkill stores a skill row and reloads the library; on failure it has already responded.
func (h *Handler) putSkill(c *gin.Context, slug, markdown string, status database.SkillStatus, mergedInto *string) bool {
	if err := h.Store.PutSkill(c, slug, markdown, status, mergedInto); err != nil {
		fail(c, err)
		return false
	}
	if err := h.Library.Reload(c); err != nil {
		fail(c, err)
		return false
	}
	return true
}

func (h *Handler) listOverlaps(c *gin.Context) {
	all, err := h.Store.MergeSuggestions(c)
	if err != nil {
		fail(c, err)
		return
	}
	// A group naming a skill that has left the library can't be merged any more.
	lib := h.Library.Get()
	out := make([]database.MergeSuggestion, 0, len(all))
	for _, g := range all {
		live := true
		for _, s := range g.Slugs {
			if _, ok := lib.Get(s); !ok {
				live = false
				break
			}
		}
		if live {
			out = append(out, g)
		}
	}
	c.JSON(http.StatusOK, out)
}

// findOverlaps asks Claude for skills that overlap and adds new groups to the open ones.
// An optional {"slugs": [...]} limits it to groups containing one of those skills.
func (h *Handler) findOverlaps(c *gin.Context) {
	var in struct {
		Slugs []string `json:"slugs"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&in); err != nil {
			badRequest(c, err.Error())
			return
		}
	}
	groups, err := h.Drafter.Overlaps(c, in.Slugs)
	if err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.AddMergeSuggestions(c, groups); err != nil {
		fail(c, err)
		return
	}
	h.listOverlaps(c)
}

func (h *Handler) dismissOverlap(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.SetMergeSuggestionStatus(c, id, "dismissed"); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// mergeSkills writes a combined draft for review; nothing changes in the library until it's approved.
func (h *Handler) mergeSkills(c *gin.Context) {
	var in struct {
		Slugs []string `json:"slugs"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if len(in.Slugs) < 2 {
		badRequest(c, "merge needs at least two skills")
		return
	}
	for _, s := range in.Slugs {
		if _, ok := h.Library.Get().Get(s); !ok {
			badRequest(c, fmt.Sprintf("unknown skill %q", s))
			return
		}
	}
	res, err := h.Drafter.Merge(c, in.Slugs)
	if err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.MarkMergeDrafted(c, in.Slugs); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, res)
}

// previewTidyTags asks Claude to consolidate the frameworks and tags in use and returns
// the rename map with every skill it would change. Nothing is saved.
func (h *Handler) previewTidyTags(c *gin.Context) {
	targets, err := authoring.LiveTargets(c, h.Store, h.Library.Get())
	if err != nil {
		fail(c, err)
		return
	}
	skills := make([]library.Skill, len(targets))
	for i, t := range targets {
		skills[i] = t.Skill
	}
	m, err := authoring.ProposeTagMap(c, h.Drafter.Model, skills)
	if err != nil {
		fail(c, err)
		return
	}
	changes, err := authoring.TidyTags(c, h.Store, targets, m, false, io.Discard)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, TidyTagsPreview{Map: m, Changes: changes})
}

// applyTidyTags saves a rename map from previewTidyTags to every skill and draft it changes.
func (h *Handler) applyTidyTags(c *gin.Context) {
	var in struct {
		Map authoring.TagMap `json:"map"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	targets, err := authoring.LiveTargets(c, h.Store, h.Library.Get())
	if err != nil {
		fail(c, err)
		return
	}
	changes, err := authoring.TidyTags(c, h.Store, targets, in.Map, true, io.Discard)
	if err != nil {
		fail(c, err)
		return
	}
	if err := h.Library.Reload(c); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, TidyTagsResult{Changed: len(changes)})
}

func (h *Handler) previewTidyThemes(c *gin.Context) {
	themes, err := h.Store.ThemeCounts(c, 500)
	if err != nil {
		fail(c, err)
		return
	}
	aliases, err := authoring.ProposeThemeAliases(c, h.Drafter.Model, themes)
	if err != nil {
		fail(c, err)
		return
	}
	named := map[string]bool{}
	for from, to := range aliases {
		named[from], named[to] = true, true
	}
	counts := map[string]int{}
	for _, t := range themes {
		if named[t.Theme] {
			counts[t.Theme] = t.Total
		}
	}
	c.JSON(http.StatusOK, TidyThemesPreview{Aliases: aliases, Counts: counts})
}

// applyTidyThemes saves the aliases the user reviewed. Notes keep their own wording.
func (h *Handler) applyTidyThemes(c *gin.Context) {
	var in struct {
		Aliases map[string]string `json:"aliases"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, err.Error())
		return
	}
	if err := h.Store.SetThemeAliases(c, in.Aliases); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, TidyThemesResult{Saved: len(in.Aliases)})
}
