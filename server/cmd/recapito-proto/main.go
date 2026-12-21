package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"recapito/server/internal/prototype"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address for the Piece 1 receive prototype")
	flag.Parse()

	srv := prototype.New(prototype.Config{
		NtfyToken:     envOrDefault("RECAPITO_PROTO_NTFY_TOKEN", "tk_proto_dev"),
		NtfyTopic:     envOrDefault("RECAPITO_PROTO_NTFY_TOPIC", "alerts"),
		GotifyToken:   envOrDefault("RECAPITO_PROTO_GOTIFY_TOKEN", "A_proto_dev"),
		DiscordSecret: envOrDefault("RECAPITO_PROTO_DISCORD_SECRET", "discord_proto_dev"),
		SlackSecret:   envOrDefault("RECAPITO_PROTO_SLACK_SECRET", "slack_proto_dev"),
	})

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("recapito receive prototype listening on %s", *addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
