package handlers

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"path"
	"path/filepath"
	"strings"

	"eddystone/internal/database"
	"eddystone/internal/imports"
)

// Limits on a conversation upload. A zip of a chat export folder is read in place (gin
// spills large uploads to a temporary file); only the chat's JSON and the media its
// messages point to are decompressed, and nothing is written to disk.
const (
	maxChatZipBytes      = 256 << 20
	maxChatUnzippedBytes = 1024 << 20
	maxChatJSONBytes     = 64 << 20
)

const errNotParticipant = "confirm that you took part in this conversation and have the right to share it"

// chatUpload is a conversation file: its name and text, and from a zip, its media.
type chatUpload struct {
	Filename string
	Content  string
	Media    []database.StagedMedia
}

// readConversation reads a conversation upload: a chat export's .json, a .zip of the
// export folder, or a text file of "Name: text" lines. withMedia false skips the
// media, for listing speakers.
func readConversation(fh *multipart.FileHeader, withMedia bool) (chatUpload, error) {
	switch strings.ToLower(filepath.Ext(fh.Filename)) {
	case ".zip":
		return readChatZip(fh, withMedia)
	case ".json":
		data, err := readUpload(fh, maxChatJSONBytes)
		return chatUpload{Filename: fh.Filename, Content: string(data)}, err
	default:
		data, err := readUpload(fh, maxDocumentBytes)
		return chatUpload{Filename: fh.Filename, Content: string(data)}, err
	}
}

func readChatZip(fh *multipart.FileHeader, withMedia bool) (chatUpload, error) {
	if fh.Size > maxChatZipBytes {
		return chatUpload{}, fmt.Errorf("%s is larger than %d MB", fh.Filename, maxChatZipBytes>>20)
	}
	f, err := fh.Open()
	if err != nil {
		return chatUpload{}, err
	}
	defer f.Close() //nolint:errcheck
	ra, ok := f.(io.ReaderAt)
	if !ok {
		return chatUpload{}, fmt.Errorf("%s can't be read as a zip", fh.Filename)
	}
	zr, err := zip.NewReader(ra, fh.Size)
	if err != nil {
		return chatUpload{}, fmt.Errorf("%s is not a zip file: %w", fh.Filename, err)
	}
	budget := int64(maxChatUnzippedBytes)
	read := func(zf *zip.File, limit int64) ([]byte, error) {
		limit = min(limit, budget)
		if int64(zf.UncompressedSize64) > limit { //nolint:gosec // a size, compared before reading
			return nil, fmt.Errorf("%s: %s is too large once unzipped", fh.Filename, zf.Name)
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close() //nolint:errcheck
		data, err := io.ReadAll(io.LimitReader(rc, limit+1))
		if int64(len(data)) > limit {
			return nil, fmt.Errorf("%s: %s is too large once unzipped", fh.Filename, zf.Name)
		}
		budget -= int64(len(data))
		return data, err
	}

	// The chat is the shallowest .json that is a chat export; media paths are relative to its folder.
	var chat *zip.File
	var content string
	for _, zf := range zr.File {
		if !strings.EqualFold(path.Ext(zf.Name), ".json") || strings.HasPrefix(path.Base(zf.Name), ".") {
			continue
		}
		if chat != nil && strings.Count(zf.Name, "/") >= strings.Count(chat.Name, "/") {
			continue
		}
		data, err := read(zf, maxChatJSONBytes)
		if err != nil {
			return chatUpload{}, err
		}
		if imports.IsChatExport(string(data)) {
			chat, content = zf, string(data)
		}
	}
	if chat == nil {
		return chatUpload{}, fmt.Errorf("%s has no chat export (.json) in it", fh.Filename)
	}
	out := chatUpload{Filename: path.Base(chat.Name), Content: content}
	if !withMedia {
		return out, nil
	}
	root := path.Dir(chat.Name)
	byName := map[string]*zip.File{}
	for _, zf := range zr.File {
		byName[zf.Name] = zf
	}
	refs, err := imports.ChatMediaRefs(content)
	if err != nil {
		return chatUpload{}, err
	}
	for _, r := range refs {
		zf := byName[path.Join(root, r.Path)]
		if zf == nil {
			continue // left out of the export
		}
		data, err := read(zf, budget)
		if err != nil {
			return chatUpload{}, err
		}
		sum := sha256.Sum256(data)
		out.Media = append(out.Media, database.StagedMedia{Path: r.Path, Kind: r.Kind, SHA256: hex.EncodeToString(sum[:]), Data: data})
	}
	return out, nil
}
