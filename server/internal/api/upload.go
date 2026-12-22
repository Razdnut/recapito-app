package api

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

// maxUploadBytes bounds a request that carries files. Files are read and
// discarded, never stored or held in memory, so an alert with a screenshot
// still arrives; everything that is kept stays under MaxBodyBytes.
const maxUploadBytes = 25 << 20

const (
	maxFileNames = 5
	maxFileName  = 100
)

var errMultipart = errors.New("multipart body is not valid")

// isFilePart is the usual way to tell a file from a form field.
func isFilePart(p *multipart.Part) bool { return p.FileName() != "" }

// uploadForm is what a multipart request holds once its files are discarded.
type uploadForm struct {
	values    map[string][]string
	files     []string // names, cleaned for display
	fileCount int
}

func (f *uploadForm) addFile(name string) {
	f.fileCount++
	if len(f.files) < maxFileNames {
		f.files = append(f.files, cleanFileName(name))
	}
}

// readUploadForm reads a multipart body part by part. isFile says which parts
// are files; their content is discarded. The other parts together stay under
// MaxBodyBytes and the whole request under maxUploadBytes.
func (s *Server) readUploadForm(w http.ResponseWriter, r *http.Request, boundary string, isFile func(*multipart.Part) bool) (uploadForm, error) {
	form := uploadForm{values: map[string][]string{}}
	if boundary == "" {
		return form, errMultipart
	}
	limit := max(maxUploadBytes, s.cfg.MaxBodyBytes)
	if r.ContentLength > limit {
		return form, errBodyTooLarge
	}
	mr := multipart.NewReader(http.MaxBytesReader(w, r.Body, limit), boundary)
	left := s.cfg.MaxBodyBytes
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return form, nil
		}
		if err != nil {
			return form, multipartError(err)
		}
		if isFile(part) {
			if _, err := io.Copy(io.Discard, part); err != nil {
				return form, multipartError(err)
			}
			form.addFile(part.FileName())
			continue
		}
		b, err := io.ReadAll(io.LimitReader(part, left+1))
		if err != nil {
			return form, multipartError(err)
		}
		// Names count too, so many empty parts cannot grow the map unbounded.
		left -= int64(len(b) + len(part.FormName()) + 1)
		if left < 0 {
			return form, errBodyTooLarge
		}
		form.values[part.FormName()] = append(form.values[part.FormName()], string(b))
	}
}

func multipartError(err error) error {
	if isTooLarge(err) {
		return errBodyTooLarge
	}
	return errMultipart
}

// cleanFileName reduces a sender's file name to a short printable base name.
func cleanFileName(name string) string {
	name = strings.ToValidUTF8(name, "")
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		return "unnamed file"
	}
	return hookTruncate(name, maxFileName)
}

// filesText names discarded files, for a notice or for a message that carried
// nothing else.
func filesText(names []string, count int) string {
	s := strings.Join(names, ", ")
	if more := count - len(names); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

// shortenTitle cuts a title that is over the limit instead of losing the alert.
func shortenTitle(title string, notices []string) (string, []string) {
	if utf8.RuneCountInString(title) <= maxTitleRunes {
		return title, notices
	}
	return hookTruncate(title, maxTitleRunes), append(notices, fmt.Sprintf("title was shortened to %d characters", maxTitleRunes))
}
