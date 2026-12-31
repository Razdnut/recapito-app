package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"recapito/server/internal/model"
	"recapito/server/internal/store"
)

const (
	maxFiles = 10 // kept with one message
	// maxFileMemory bounds the files being received at one moment, by all
	// senders: a file is held in memory until its message is stored.
	maxFileMemory = 64 << 20
	// downloadTimeout replaces the server's write timeout, which a large file
	// on a slow mobile connection would not meet.
	downloadTimeout = 5 * time.Minute
	fileType        = "application/octet-stream"
	unnamedFile     = "unnamed file"
)

// imageTypes are the ones a browser and Android show without running anything.
// SVG is not one of them: it can hold scripts.
var imageTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// imageType returns the image type of content, or "". What the sender says the
// file is does not count.
func imageType(content []byte) string {
	if t := http.DetectContentType(content); imageTypes[t] != "" {
		return t
	}
	return ""
}

// fileIntake collects the files of one request, within the limits. A file that
// cannot be kept is read and discarded, so it never costs the alert.
type fileIntake struct {
	s       *Server
	ctx     context.Context
	perFile int64
	left    int64 // for all the files of the message
	kept    []model.Attachment
	names   []string // of all the files, kept or not
	count   int
	lost    []lostFiles
}

type lostFiles struct {
	reason string
	names  []string
	count  int
}

// newIntake reads the limits. ctx is the request's.
func (s *Server) newIntake(ctx context.Context) *fileIntake {
	in := &fileIntake{s: s, ctx: ctx}
	set, err := s.st.Settings(ctx)
	if err != nil {
		s.log.Error("storage error", "op", "attachment settings", "err", err.Error())
	}
	in.perFile = set.MaxAttachmentBytes
	// One message must not push out most of the others.
	in.left = set.MaxStorageBytes / 4
	return in
}

// take reads one file to its end and keeps it if it can. The error is a
// failure to read the request.
func (in *fileIntake) take(name string, r io.Reader) error {
	name = cleanFileName(name)
	data, reason, err := in.read(r)
	if err != nil {
		return err
	}
	if reason == "" {
		a := model.Attachment{Name: name, Type: imageType(data), Data: data}
		if name == unnamedFile {
			a.Name = "attachment" + imageTypes[a.Type]
		}
		if a.Type == "" {
			a.Type = fileType
		}
		name = a.Name
		in.left -= int64(len(data))
		in.kept = append(in.kept, a)
	} else {
		in.lose(name, reason)
	}
	in.count++
	if len(in.names) < maxFileNames {
		in.names = append(in.names, name)
	}
	return nil
}

func (in *fileIntake) lose(name, reason string) {
	i := 0
	for i < len(in.lost) && in.lost[i].reason != reason {
		i++
	}
	if i == len(in.lost) {
		in.lost = append(in.lost, lostFiles{reason: reason})
	}
	l := &in.lost[i]
	l.count++
	if len(l.names) < maxFileNames {
		l.names = append(l.names, name)
	}
}

// read returns the content, or the reason why it is not kept.
func (in *fileIntake) read(r io.Reader) (data []byte, reason string, err error) {
	switch {
	case in.perFile == 0:
		reason = "keeping files is turned off in Settings"
	case len(in.kept) == maxFiles:
		reason = fmt.Sprintf("a message keeps at most %d", maxFiles)
	}
	limit := min(in.perFile, in.left)
	var buf bytes.Buffer
	for reason == "" {
		const step = 64 << 10
		// Given back when the request ends.
		total := in.s.fileMemory.Add(step)
		context.AfterFunc(in.ctx, func() { in.s.fileMemory.Add(-step) })
		if total > maxFileMemory {
			reason = "the server was receiving too many at once"
			break
		}
		_, err := io.CopyN(&buf, r, step)
		if int64(buf.Len()) > limit {
			reason = "larger than " + sizeText(limit)
			break
		}
		if err == io.EOF {
			return buf.Bytes(), "", nil
		}
		if err != nil {
			return nil, "", err
		}
	}
	_, err = io.Copy(io.Discard, r)
	return nil, reason, err
}

func sizeText(n int64) string {
	if n >= 1<<20 {
		return strconv.FormatFloat(float64(n*10>>20)/10, 'f', -1, 64) + " MiB"
	}
	return strconv.FormatInt(n>>10, 10) + " KiB"
}

// takeBase64 keeps a file that came inside a JSON body, which is already in memory.
func (in *fileIntake) takeBase64(name, content string) bool {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(content))
	return err == nil && len(data) > 0 && in.take(name, bytes.NewReader(data)) == nil
}

// link adds the address of a file. The server never opens it: a sender could
// otherwise make it reach other machines on its network.
func (in *fileIntake) link(name, address string) {
	if len(in.kept) == maxFiles {
		in.lose(cleanFileName(name), fmt.Sprintf("a message keeps at most %d", maxFiles))
		return
	}
	if strings.TrimSpace(name) == "" {
		u, _ := url.Parse(address) // the caller has checked it
		if name = path.Base(u.Path); name == "." || name == "/" {
			name = u.Host
		}
	}
	a := model.Attachment{Name: cleanFileName(name), URL: address}
	in.kept = append(in.kept, a)
	in.count++
	if len(in.names) < maxFileNames {
		in.names = append(in.names, a.Name)
	}
}

// text names the files, for a message that carries nothing else.
func (in *fileIntake) text() string { return "Files received: " + filesText(in.names, in.count) }

// notices says which files were not kept, and why; lead opens each one.
func (in *fileIntake) notices(lead string) []string {
	var out []string
	for _, l := range in.lost {
		out = append(out, fmt.Sprintf("%s (%s): %s", lead, l.reason, filesText(l.names, l.count)))
	}
	return out
}

// handleAttachment sends a stored file. Only the image types above keep their
// type, and every file is marked as a download, so nothing a sender uploads
// can open as a page of the admin web app; an <img> shows it all the same.
func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readerAuth(w, r); !ok {
		return
	}
	a, err := s.st.Attachment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.storeError(w, "attachment", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.Type)
	h.Set("Content-Length", strconv.FormatInt(a.Size, 10))
	h.Set("Content-Disposition", contentDisposition(a.Name))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(downloadTimeout))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	for seq, sent := 0, int64(0); sent < a.Size; seq++ {
		data, err := s.st.AttachmentChunk(r.Context(), a.ID, seq)
		if err != nil {
			// Too late for another answer. Fewer bytes than announced close the
			// connection, which tells the reader that the file is not whole.
			if !errors.Is(err, store.ErrNotFound) && r.Context().Err() == nil {
				s.log.Error("storage error", "op", "attachment chunk", "err", err.Error())
			}
			return
		}
		if _, err := w.Write(data); err != nil {
			return
		}
		sent += int64(len(data))
	}
}

func contentDisposition(name string) string {
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": name}); v != "" {
		return v
	}
	return "attachment"
}
