.PHONY: build check check-server check-web check-android

check: check-server check-web check-android

check-server:
	cd server && go vet ./... && go test -count=1 ./... && go build ./...

check-web:
	cd web && npm run check

check-android:
	cd android && ./gradlew testDebugUnitTest assembleDebug

# Builds the web app, copies it where the Go binary embeds it, then builds the binary.
build:
	cd web && npm ci && npm run build
	find server/internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -r web/dist/. server/internal/webui/dist/
	cd server && go build -o bin/recapito ./cmd/recapito
