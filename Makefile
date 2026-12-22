.PHONY: secret-scan image smoke-image smoke-compose smoke-proxy build check check-server check-web check-android check-release

check: check-server check-web check-android check-release

secret-scan:
	scripts/secret-scan-test.sh "$$(command -v gitleaks)"
	scripts/secret-scan.sh "$$(command -v gitleaks)"

check-server:
	cd server && go vet ./... && go test -count=1 ./... && go build ./...

check-web:
	cd web && npm run check

check-android:
	cd android && ./gradlew testDebugUnitTest assembleDebug

check-release:
	scripts/release-test.sh

# Builds the web app, copies it where the Go binary embeds it, then builds the binary.
build:
	cd web && npm ci && npm run build
	find server/internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
	cp -r web/dist/. server/internal/webui/dist/
	cd server && go build -o bin/recapito ./cmd/recapito

# Needs Docker with buildx. Builds the container image for this machine's architecture.
image:
	docker buildx build --load --build-arg VERSION=dev -t recapito:dev .

smoke-image:
	docker buildx build --load --build-arg VERSION=old -t recapito:old .
	docker buildx build --load --build-arg VERSION=new -t recapito:new .
	scripts/smoke-image.sh recapito:old recapito:new

# Needs Docker with buildx, jq and curl. Writes a Compose folder with
# deploy/generate-compose.sh for a local port and data folder, then starts it.
smoke-compose: image
	scripts/smoke-compose.sh recapito:dev

# Needs Docker with buildx and Compose v2.24 or later, and openssl. Runs the
# image behind each supplied reverse proxy configuration.
smoke-proxy: image
	scripts/proxy-smoke.sh recapito:dev
