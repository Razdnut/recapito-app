package api_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"recapito/server/internal/model"
)

const png = "\x89PNG\r\n\x1a\n" + "pixels"

func (e *env) download(id, bearer string) resp {
	return e.do(req{method: "GET", path: "/api/v1/attachments/" + id, bearer: bearer})
}

// one returns the only attachment of the only message, and forgets the message list.
func (e *env) one(text string) model.Attachment {
	e.t.Helper()
	m := e.byText(text)
	if len(m.Attachments) != 1 {
		e.t.Fatalf("%q has attachments %+v, want one", text, m.Attachments)
	}
	return m.Attachments[0]
}

// Intent: a file sent in any format that carries files can be downloaded, byte
// for byte, by the phone and by the signed-in admin.
func TestFilesOfEveryFormatCanBeDownloaded(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, phone := e.pairDevice(a, "Pixel")
	cred := map[string]string{}
	for _, p := range []string{"ntfy", "gotify", "discord", "webhook", "apprise", "telegram"} {
		_, cred[p] = e.createIntegration(a, p, p)
	}
	content := png + strings.Repeat("0123456789", 60000) // spans several stored pieces
	form := func(fields map[string]string) (string, string) {
		return multipartBody(t, fields, map[string]string{"files[0]": content})
	}
	ct, body := form(map[string]string{"payload_json": `{"content":"discord"}`})
	wantStatus(t, "discord", e.hook("/hooks/discord/"+cred["discord"], ct, body), 204)
	ct, body = form(map[string]string{"message": "gotify"})
	wantStatus(t, "gotify", gotifyPost(e, "/message", map[string]string{"X-Gotify-Key": cred["gotify"]}, ct, body), 200)
	ct, body = form(map[string]string{"message": "webhook"})
	wantStatus(t, "webhook", e.hook("/hooks/webhook/"+cred["webhook"], ct, body), 200)
	ct, body = form(map[string]string{"body": "apprise"})
	wantStatus(t, "apprise", e.hook("/notify/"+cred["apprise"], ct, body), 200)
	ct, body = form(map[string]string{"caption": "telegram"})
	wantStatus(t, "telegram", e.hook("/bot"+cred["telegram"]+"/sendPhoto", ct, body), 200)
	hdr := ntfyAuthHdr(cred["ntfy"])
	hdr["Filename"], hdr["Message"] = "a.txt", "ntfy"
	wantStatus(t, "ntfy", e.send("PUT", "/alerts", hdr, content), 200)

	for p := range cred {
		at := e.one(p)
		if at.Name != "a.txt" || at.Type != "image/png" || at.Size != int64(len(content)) || at.URL != "" {
			t.Errorf("%s: %+v", p, at)
		}
		for who, r := range map[string]resp{"phone": e.download(at.ID, phone), "admin": e.do(a.req("GET", "/api/v1/attachments/"+at.ID, nil))} {
			if r.Status != 200 || string(r.Body) != content {
				t.Errorf("%s as %s: status %d, %d bytes", p, who, r.Status, len(r.Body))
			}
		}
	}
}

// Intent: only readers get files, and nothing a sender uploads can open as a
// page of the admin web app, whatever the sender calls it.
func TestAttachmentIsPrivateAndInert(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, phone := e.pairDevice(a, "Pixel")
	_, cred := e.createIntegration(a, "N", "ntfy")
	hdr := ntfyAuthHdr(cred)
	hdr["Filename"], hdr["Message"], hdr["Content-Type"] = `evil".svg`, "svg", "image/svg+xml"
	wantStatus(t, "svg", e.send("PUT", "/alerts", hdr, `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 200)
	at := e.one("svg")
	r := e.download(at.ID, phone)
	wantStatus(t, "download", r, 200)
	if ct := r.Header.Get("Content-Type"); at.Type != "application/octet-stream" || ct != at.Type {
		t.Errorf("type %q, sent as %q", at.Type, ct)
	}
	if d := r.Header.Get("Content-Disposition"); d != `attachment; filename="evil\".svg"` {
		t.Errorf("Content-Disposition %q", d)
	}
	if !strings.Contains(r.Header.Get("Content-Security-Policy"), "sandbox") || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", r.Header)
	}
	wantStatus(t, "no credential", e.download(at.ID, ""), 401)
	wantStatus(t, "source credential", e.download(at.ID, cred), 401)
	wantStatus(t, "unknown file", e.download("att_none", phone), 404)
	id, gone := e.pairDevice(a, "Old")
	wantStatus(t, "revoke", e.do(a.req("DELETE", "/api/v1/admin/devices/"+id, nil)), 204)
	wantStatus(t, "revoked phone", e.download(at.ID, gone), 401)
}

// Intent: a file goes with its message, however the message goes, and leaves
// nothing in the database.
func TestFilesGoWithTheirMessage(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	a := e.login()
	_, cred := e.createIntegration(a, "N", "ntfy")
	send := func(text string, size int) {
		hdr := ntfyAuthHdr(cred)
		hdr["Filename"], hdr["Message"] = "f.bin", text
		wantStatus(t, text, e.send("PUT", "/alerts", hdr, strings.Repeat("\xff", size)), 200)
	}
	db, err := sql.Open("sqlite", e.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	left := func(after string, want int) {
		t.Helper()
		var files, orphans, counted, held int
		if err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM attachments),
			(SELECT COUNT(*) FROM attachment_chunks WHERE attachment_id NOT IN (SELECT id FROM attachments)),
			(SELECT total_bytes FROM message_stats),
			(SELECT COALESCE(SUM(LENGTH(data)), 0) FROM attachment_chunks)`).Scan(&files, &orphans, &counted, &held); err != nil {
			t.Fatal(err)
		}
		if files != want || orphans != 0 || counted < held || want == 0 && counted != 0 {
			t.Errorf("after %s: %d files, want %d; %d orphans; %d bytes counted, %d held", after, files, want, orphans, counted, held)
		}
	}
	send("one", 300<<10)
	left("sending", 1)
	wantStatus(t, "delete", e.do(a.req("DELETE", "/api/v1/admin/messages/"+e.byText("one").ID, nil)), 204)
	left("deleting the message", 0)
	send("two", 10)
	wantStatus(t, "clear", e.do(a.req("DELETE", "/api/v1/admin/messages", nil)), 204)
	left("clearing", 0)
	send("three", 10)
	e.clk.Advance(8 * 24 * 3600e9)
	if _, err := e.st.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	left("expiry", 0)
	limit := int64(4 << 20)
	if _, err := e.st.UpdateSettings(ctx, nil, &limit, nil); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		send("flood", 900<<10)
	}
	left("the storage limit", 4)
}

// Intent: the admin chooses the largest file, or none, and a file that is not
// kept says why without costing the alert.
func TestFileLimitsKeepTheAlert(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "D", "discord")
	post := func(text string, files map[string]string) model.Message {
		t.Helper()
		ct, body := multipartBody(t, map[string]string{"payload_json": `{"content":"` + text + `"}`}, files)
		wantStatus(t, text, e.hook("/hooks/discord/"+cred, ct, body), 204)
		return e.byText(text)
	}
	set := func(n int64, want int) {
		t.Helper()
		wantStatus(t, "settings", e.do(a.req("PATCH", "/api/v1/admin/settings", map[string]int64{"max_attachment_bytes": n})), want)
	}
	check := func(m model.Message, kept int, notice string) {
		t.Helper()
		if n := strings.Join(m.Metadata.FallbackNotices, "|"); len(m.Attachments) != kept || n != notice {
			t.Errorf("%s: %d files, notices %q; want %d, %q", m.Text, len(m.Attachments), n, kept, notice)
		}
	}
	set(1<<20, 200)
	check(post("exact", map[string]string{"files[0]": strings.Repeat("a", 1<<20)}), 1, "")
	check(post("over", map[string]string{"files[0]": strings.Repeat("a", 1<<20+1)}), 0, "discord files were not stored (larger than 1 MiB): a.txt")
	many := map[string]string{}
	for i := range 12 {
		many["files["+string(rune('a'+i))+"]"] = "x"
	}
	check(post("many", many), 10, "discord files were not stored (a message keeps at most 10): a.txt, a.txt")
	set(0, 200)
	check(post("off", map[string]string{"files[0]": "x"}), 0, "discord files were not stored (keeping files is turned off in Settings): a.txt")
	set(-1, 400)
	set(26<<20, 400)
}

// Intent: an address sent as an attachment reaches the reader as a link and is
// never opened by the server.
func TestAttachmentAddressIsKeptAndNotFetched(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "N", "ntfy")
	_, hook := e.createIntegration(a, "D", "discord")
	hdr := ntfyAuthHdr(cred)
	hdr["Attach"], hdr["Filename"] = "https://cam.example.com/shot.png?k=1", "door.png"
	wantStatus(t, "header", e.send("POST", "/alerts", hdr, "by header"), 200)
	wantStatus(t, "json", e.send("POST", "/", ntfyAuthHdr(cred), `{"topic":"alerts","message":"by json","attach":"https://cam.example.com/shot.png"}`), 200)
	wantStatus(t, "embed", e.hook("/hooks/discord/"+hook, "application/json", `{"content":"by embed","embeds":[{"title":"t","image":{"url":"https://cam.example.com/shot.png"}}]}`), 204)
	for text, want := range map[string]model.Attachment{
		"by header": {Name: "door.png", URL: "https://cam.example.com/shot.png?k=1"},
		"by json":   {Name: "shot.png", URL: "https://cam.example.com/shot.png"},
		"by embed":  {Name: "shot.png", URL: "https://cam.example.com/shot.png"},
	} {
		if at := e.one(text); at.ID != "" || at.Name != want.Name || at.URL != want.URL {
			t.Errorf("%s: %+v", text, at)
		}
		if n := e.byText(text).Metadata.FallbackNotices; len(n) != 0 {
			t.Errorf("%s: notices %q", text, n)
		}
	}
	// An embed that shows one of the files in the request has nothing missing.
	ct, body := multipartBody(t, map[string]string{"payload_json": `{"content":"own file","embeds":[{"title":"t","image":{"url":"attachment://a.txt"}}]}`}, map[string]string{"files[0]": png})
	wantStatus(t, "own file", e.hook("/hooks/discord/"+hook, ct, body), 204)
	if e.one("own file").ID == "" || len(e.byText("own file").Metadata.FallbackNotices) != 0 {
		t.Errorf("own file: %+v", e.byText("own file"))
	}
}

// Intent: "curl -T photo.jpg" with nothing else, ntfy's own example, delivers the photo.
func TestNtfyBareImage(t *testing.T) {
	e := newEnv(t, nil)
	a := e.login()
	_, cred := e.createIntegration(a, "N", "ntfy")
	wantStatus(t, "photo", e.send("PUT", "/alerts", ntfyAuthHdr(cred), png+"\xff"), 200)
	if at := e.one("You received a file: attachment.png"); at.Name != "attachment.png" || at.Type != "image/png" {
		t.Errorf("%+v", at)
	}
}
