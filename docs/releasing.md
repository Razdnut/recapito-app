# Releasing

A release is cut by changing the [`VERSION`](../VERSION) file on `main`, or by pushing a version tag. The [Release workflow](../.github/workflows/release.yml) then builds and signs the Android APK, builds and pushes the container image, and publishes a GitHub release only once both have succeeded.

| A tag such as `v0.2.0` produces | Where |
| --- | --- |
| `recapito-0.2.0.apk`, signed with the project's upload key | Attached to the GitHub release |
| `SHA256SUMS` for the APK | Attached to the GitHub release |
| Release notes: install pointers, the APK's signing certificate digest, and the commits since the previous release grouped by type | The GitHub release's description |
| Image tags `0.2.0`, `0.2` and `sha-<commit>` for `linux/amd64` and `linux/arm64` | `ghcr.io/razdnut/recapito-app` |

`latest` keeps following `main`, as described in [install](install.md#image-access-and-local-build).

## Version tags

Use `vMAJOR.MINOR.PATCH`, such as `v0.2.0`, for a release and `vMAJOR.MINOR.PATCH-rc.N`, such as `v0.2.0-rc.1`, for a release candidate. A release candidate is published as a GitHub pre-release and does not get the `MAJOR.MINOR` image tag. The workflow refuses any other tag form.

The tag sets the APK's `versionName` (the tag without its `v`) and `versionCode`. Android installs an update only over a lower `versionCode`, so [`scripts/release-version.sh`](../scripts/release-version.sh) computes one that grows with every release, candidates included:

```text
versionCode = MAJOR × 1000000 + MINOR × 10000 + PATCH × 100 + (N for rc.N, 99 for a release)
```

| Tag | `versionCode` |
| --- | --- |
| `v0.2.0-rc.1` | 20001 |
| `v0.2.0-rc.2` | 20002 |
| `v0.2.0` | 20099 |
| `v0.2.1` | 20199 |
| `v1.0.0` | 1000099 |

For that order to hold, `MINOR` and `PATCH` must stay below 100 and `N` below 99. Do not edit `versionCode` or `versionName` in `android/app/build.gradle.kts` for a release; those values only label local builds.

## Set up the signing key once

Every APK of a release is signed with the same upload key. Android refuses to install an update signed with a different key, so people who installed an earlier APK would have to uninstall it, losing the app's data, before installing one signed with a new key. Create the key once and keep it. On a tag push, [`scripts/release-apk.sh`](../scripts/release-apk.sh) compares the APK's certificate digest with the one the Release workflow expects and stops before any release or image tag is published when they differ. The container image job waits for the APK job for the same reason.

1. Create the keystore with a JDK's `keytool`, outside the repository. It asks for a password; for a PKCS12 keystore, the key uses the same password.

   ```bash
   keytool -genkeypair -keystore recapito-upload.jks -storetype PKCS12 \
     -alias recapito -keyalg RSA -keysize 4096 -validity 10000 -dname "CN=Recapito"
   ```

2. Add four repository secrets in **Settings → Secrets and variables → Actions**, or with the GitHub CLI from the folder that holds the keystore. `gh secret set NAME` without `--body` asks for the value, which keeps it out of your shell history.

   ```bash
   base64 -w0 recapito-upload.jks | gh secret set ANDROID_KEYSTORE_BASE64   # macOS: base64 -i recapito-upload.jks
   gh secret set ANDROID_KEYSTORE_PASSWORD
   gh secret set ANDROID_KEY_ALIAS --body recapito
   gh secret set ANDROID_KEY_PASSWORD                                   # the same password
   ```

3. Back up `recapito-upload.jks` and its password somewhere other than the computer that made them, such as a password manager. GitHub never shows a secret's value again.

Only a tag push reads these secrets. When one is missing, the release stops at the **Signing key** step with an error naming it, and nothing is published.

## Cut a release

Change the version in the `VERSION` file, such as `0.6.0`, in the pull request that should be released, and merge it. When `CI` has passed on `main`, the [Tag workflow](../.github/workflows/tag.yml) runs the [secret scan](security.md#keep-secrets-out-of-the-repository), tags that commit and starts the Release workflow. A merge that leaves `VERSION` alone releases nothing, and a version older than the latest release is refused. Then check the release as in step 4 below.

### By hand


1. Check that the latest `CI` and `Container image` runs on `main` succeeded, and run the [secret scan](security.md#keep-secrets-out-of-the-repository) by hand.
2. Tag the commit on `main` and push the tag:

   ```bash
   git switch main && git pull --ff-only
   git tag -a v0.2.0 -m "Recapito 0.2.0"
   git push origin v0.2.0
   ```

3. Follow the **Release** run in the repository's **Actions** tab. Its **GitHub release** job runs once **Signed APK and release notes** and **Container image** have both succeeded.
4. Open the release, check its notes and download the APK. `sha256sum -c SHA256SUMS` should print `OK`, and `apksigner verify --print-certs recapito-0.2.0.apk` should print the certificate digest that the notes show.

If a job fails, fix the cause and choose **Re-run failed jobs**; the release job updates a release it already created instead of failing. Do not move or reuse a tag after its release is published, because the image tags and the APK's `versionCode` already belong to it. Publish a new patch version instead.

## Dry runs on pull requests

A pull request that changes `android/`, `scripts/release-*.sh` or the Release workflow runs the APK job as if `v0.0.0-rc.1` had been tagged. It signs with a throwaway key generated in the job, never the upload key, and writes the notes it would publish to the run's summary. The APK and notes are kept as the run's `release` artifact for seven days. The dry run publishes no image and no release.

To run the release script checks, `scripts/release-test.sh` (also `make check-release`), you need bash, git, `sha256sum` and `keytool` from JDK 21: the script uses `$JAVA_HOME/bin/keytool` when `JAVA_HOME` is set and `keytool` on `PATH` otherwise. The Release workflow runs it after setting up the same JDK.

To build a signed APK on your own machine, make a throwaway keystore as in step 1 above and run [`scripts/release-apk.sh`](../scripts/release-apk.sh) with the variables its header lists. [`scripts/release-test.sh`](../scripts/release-test.sh), also run by `make check-release`, checks the version and notes scripts.

[Back to the documentation index](README.md)
