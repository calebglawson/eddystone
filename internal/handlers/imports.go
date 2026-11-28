package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"eddystone/internal/database"
	"eddystone/internal/imports"

	"github.com/gin-gonic/gin"
)

const maxDocumentBytes = 5 << 20

var dateInName = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})`)

func readUpload(fh *multipart.FileHeader, limit int64) ([]byte, error) {
	if fh.Size > limit {
		return nil, fmt.Errorf("%s is larger than %d MB", fh.Filename, limit>>20)
	}
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck
	return io.ReadAll(io.LimitReader(f, limit))
}

// documentTitle prefers a Vibe JSON export's title, else the file name.
func documentTitle(filename string, content []byte) string {
	if strings.EqualFold(filepath.Ext(filename), ".json") {
		var doc struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(content, &doc) == nil && strings.TrimSpace(doc.Title) != "" {
			return strings.TrimSpace(doc.Title)
		}
	}
	return strings.TrimSuffix(filename, filepath.Ext(filename))
}

// createDocuments validates every file before storing any, so a bad file
// doesn't leave half an upload behind.
func (h *Handler) createDocuments(c *gin.Context) {
	form, err := c.MultipartForm()
	if err != nil {
		badRequest(c, "expected a multipart form")
		return
	}
	kind := c.DefaultPostForm("kind", "personal_note")
	var selfLabel *string
	switch kind {
	case "personal_note":
	case "transcript":
		if c.PostForm("consent") != "true" {
			badRequest(c, errNoConsent)
			return
		}
		if v := strings.TrimSpace(c.PostForm("self_label")); v != "" {
			selfLabel = &v
		}
	default:
		badRequest(c, "kind must be personal_note or transcript")
		return
	}
	var date *time.Time
	if v := c.PostForm("occurred_on"); v != "" {
		t, err := time.Parse("2006-01-02", v)
		if err != nil {
			badRequest(c, "occurred_on must be YYYY-MM-DD")
			return
		}
		date = &t
	}
	files := form.File["files"]
	if len(files) == 0 {
		badRequest(c, "at least one file is required")
		return
	}
	if kind == "transcript" && len(files) != 1 {
		badRequest(c, "upload one transcript at a time")
		return
	}

	var docs []database.NewDocument
	for _, fh := range files {
		data, err := readUpload(fh, maxDocumentBytes)
		if err != nil {
			badRequest(c, err.Error())
			return
		}
		if err := imports.Prepare(kind, fh.Filename, string(data), selfLabel); err != nil {
			badRequest(c, err.Error())
			return
		}
		d := database.NewDocument{Kind: kind, Title: documentTitle(fh.Filename, data), OccurredOn: date, Filename: fh.Filename, Content: string(data),
			SelfLabel: selfLabel, ConsentConfirmed: kind == "transcript"}
		if d.OccurredOn == nil {
			if m := dateInName.FindString(fh.Filename); m != "" {
				if t, err := time.Parse("2006-01-02", m); err == nil {
					d.OccurredOn = &t
				}
			}
		}
		docs = append(docs, d)
	}
	out := make([]database.Document, 0, len(docs))
	for _, d := range docs {
		doc, err := h.Store.CreateDocument(c, d)
		if err != nil {
			fail(c, err)
			return
		}
		out = append(out, doc)
	}
	h.ImportWorker.Wake()
	c.JSON(http.StatusCreated, out)
}

const errNoConsent = "confirm that everyone in the conversation agreed to be recorded and transcribed"

// transcriptSpeakers reads an uploaded transcript and lists its speaker labels, so
// the user can say which one is them before uploading it.
func (h *Handler) transcriptSpeakers(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		badRequest(c, "a transcript file is required")
		return
	}
	data, err := readUpload(fh, maxDocumentBytes)
	if err != nil {
		badRequest(c, err.Error())
		return
	}
	turns, err := imports.ParseTranscript(fh.Filename, string(data))
	if err != nil {
		badRequest(c, fh.Filename+": "+err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"speakers": imports.Speakers(turns)})
}

func (h *Handler) listDocuments(c *gin.Context) {
	docs, err := h.Store.Documents(c)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, docs)
}

func (h *Handler) getDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	d, err := h.Store.Document(c, id)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, d)
}

func (h *Handler) redigestDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if _, err := h.Store.Document(c, id); err != nil {
		fail(c, err)
		return
	}
	if err := h.Store.RequeueDocument(c, id); err != nil {
		fail(c, err)
		return
	}
	h.ImportWorker.Wake()
	c.Status(http.StatusAccepted)
}

func (h *Handler) deleteDocument(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteDocument(c, id); err != nil && !errors.Is(err, database.ErrNotFound) {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
