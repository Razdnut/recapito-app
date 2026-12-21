// Command hook-recorder is a recording proxy for the sender tests in
// scripts/e2e-senders.sh. A sender posts to /<label>/hooks/<protocol>/<secret>;
// the recorder forwards the request to the server under test without the label
// and writes the exact request and the server's answer to a fixture file.
//
// A label starting with "flaky-" gets an injected 503 with Retry-After on its
// first -flaky requests, which are not forwarded. This is how the harness shows
// a sender's own retry logic against a server that refused: the real 503 path
// is covered by Go tests, which can lock SQLite.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type fixture struct {
	Request  fixtureRequest  `json:"request"`
	Response fixtureResponse `json:"response"`
	Meta     map[string]any  `json:"meta"`
}

type fixtureRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type fixtureResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

var labelRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func main() {
	listen := flag.String("listen", "0.0.0.0:9090", "listen address")
	upstream := flag.String("upstream", "http://127.0.0.1:8080", "server under test")
	out := flag.String("out", "", "fixture directory")
	sender := flag.String("sender", "", "sender name for the fixture meta")
	image := flag.String("image", "", "sender image for the fixture meta")
	flaky := flag.Int("flaky", 2, "injected 503s for each flaky- label")
	flag.Parse()
	if *out == "" {
		log.Fatal("-out is required")
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	seq := map[string]int{}
	injected := map[string]int{}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/")
		label, path, found := strings.Cut(rest, "/")
		if !found || !labelRE.MatchString(label) {
			http.Error(w, "path must start with /<label>/", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		fix := fixture{Request: fixtureRequest{
			Method: r.Method, Path: maskSecret("/" + path + queryOf(r)), Headers: keptHeaders(r.Header), Body: string(body),
		}, Meta: map[string]any{"sender": *sender, "image": *image, "label": label}}

		mu.Lock()
		seq[label]++
		n := seq[label]
		inject := strings.HasPrefix(label, "flaky-") && injected[label] < *flaky
		if inject {
			injected[label]++
		}
		mu.Unlock()

		if inject {
			fix.Meta["injected_fault"] = true
			fix.Response = fixtureResponse{Status: 503, Headers: map[string]string{"Retry-After": "1"}, Body: "injected by hook-recorder"}
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(503)
			fmt.Fprint(w, fix.Response.Body)
		} else {
			req, _ := http.NewRequest(r.Method, *upstream+"/"+path+queryOf(r), bytes.NewReader(body))
			req.Header = r.Header.Clone()
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				http.Error(w, "upstream: "+err.Error(), http.StatusBadGateway)
				return
			}
			defer res.Body.Close()
			rb, _ := io.ReadAll(res.Body)
			fix.Response = fixtureResponse{Status: res.StatusCode, Headers: map[string]string{}, Body: string(rb)}
			for _, h := range []string{"Content-Type", "Retry-After"} {
				if v := res.Header.Get(h); v != "" {
					fix.Response.Headers[h] = v
					w.Header().Set(h, v)
				}
			}
			w.WriteHeader(res.StatusCode)
			w.Write(rb)
		}
		data, _ := json.MarshalIndent(fix, "", "  ")
		name := filepath.Join(*out, fmt.Sprintf("%s-%02d.json", label, n))
		if err := os.WriteFile(name, append(data, '\n'), 0o644); err != nil {
			log.Print(err)
		}
	})
	log.Fatal(http.ListenAndServe(*listen, nil))
}

func queryOf(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

var secretRE = regexp.MustCompile(`(/hooks/[a-z]+/)[^/?]+`)

// maskSecret keeps recorded fixtures free of the disposable secret the sender used.
func maskSecret(p string) string { return secretRE.ReplaceAllString(p, "${1}{secret}") }

func keptHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for _, k := range []string{"Content-Type", "User-Agent"} {
		if v := h.Get(k); v != "" {
			out[k] = v
		}
	}
	return out
}
