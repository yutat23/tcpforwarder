# Releasing tcpforwarder

The application version is stored in `VERSION`, displayed in the UI, and must
match the release tag. Keep `wails.json` `info.productVersion` at the same value
so local packaged builds also contain the correct macOS bundle version.

## Prepare a release

1. Update `VERSION` and `wails.json` to the new semantic version.
2. Generate the frontend and run the test suite:

   ```bash
   npm ci --prefix frontend
   npm run build --prefix frontend
   go test -race ./...
   ```

3. Build and inspect the Universal app:

   ```bash
   wails build -platform darwin/universal -clean
   lipo -archs build/bin/tcpforwarder.app/Contents/MacOS/tcpforwarder
   /usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' \
     build/bin/tcpforwarder.app/Contents/Info.plist
   ```

   The executable must contain both `arm64` and `x86_64`, and the bundle version
   must match `VERSION`.

4. Commit the verified release changes, create an annotated matching tag, and
   push the commit followed by the tag:

   ```bash
   VERSION="$(tr -d '[:space:]' < VERSION)"
   git tag -a "v${VERSION}" -m "tcpforwarder v${VERSION}"
   git push origin main
   git push origin "v${VERSION}"
   ```

The tag starts `.github/workflows/release.yml`. GitHub Actions rebuilds the app,
verifies both CPU architectures, and attaches the Universal ZIP and SHA-256
checksum to the GitHub Release.

## Signing

Wails currently ad-hoc signs the app. Apple Developer ID signing and
notarization are not part of the release workflow.
