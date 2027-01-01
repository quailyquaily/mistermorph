# OS Signing

This document describes release signing for desktop and CLI builds distributed outside app stores.

Signing does not make a build safe by itself. It gives the operating system a publisher identity, protects the artifact from unnoticed modification, and lets OS reputation systems make a better decision.

## Release Assets

The tag release workflow builds these desktop assets:

- macOS: `MrMorph-darwin-arm64.dmg`
- Windows: `MrMorph-windows-amd64.zip`
- Linux: `MrMorph-linux-amd64.AppImage` and `MrMorph-linux-amd64.deb`

macOS signs and notarizes the `.app` and `.dmg`.

The macOS CLI archive (`morph_<version>_darwin_arm64.tar.gz`) carries a signed and notarized `morph` as well. See [macOS CLI](#macos-cli).

Windows should sign the executables inside the zip:

- `MrMorph.exe`
- `morph.exe`

The zip itself does not need an Authenticode signature. If we later ship an installer, sign the installer too.

Linux AppImage and deb signing are not part of the current release path. There is no Gatekeeper-equivalent step in the current Linux packaging flow.

## macOS

macOS distribution outside the Mac App Store needs Developer ID signing and notarization.

Gatekeeper checks the Developer ID signature and the notarization ticket when users launch the app.

### Required Apple Setup

You need an Apple Developer Program membership. A Mac is not required: the steps below work on Linux with `openssl`, and the release runner does all the macOS-only work. [Apple Signing Setup on Linux](apple_signing_linux.md) walks through every step, including what can go wrong on the first release. Only the team's Account Holder can create a Developer ID certificate. An Admin can create the API key.

#### 1. Developer ID Application certificate

1. Create a private key and a certificate signing request:

   ```bash
   mkdir -p ~/apple-signing && cd ~/apple-signing && umask 077
   openssl req -new -newkey rsa:2048 -nodes \
     -keyout developer_id.key -out developer_id.csr \
     -subj "/emailAddress=you@example.com/CN=Example Inc/C=US"
   ```

   `developer_id.key` is the private key. Anyone who has it can sign software as your team.

2. Sign in to `https://developer.apple.com/account`, open Certificates, IDs & Profiles → Certificates, and click `+`.
3. Choose **Developer ID Application** (not "Developer ID Installer", and not "Apple Distribution"). Select the G2 Sub-CA profile type, upload `developer_id.csr`, and download the certificate as `developer_id.cer`.
4. Build the `.p12` from the certificate, the private key and Apple's Developer ID intermediate certificate:

   ```bash
   curl -fsSLO https://www.apple.com/certificateauthority/DeveloperIDG2CA.cer
   openssl x509 -inform DER -in developer_id.cer -out developer_id.pem
   openssl x509 -inform DER -in DeveloperIDG2CA.cer -out DeveloperIDG2CA.pem
   openssl pkcs12 -export \
     -inkey developer_id.key -in developer_id.pem -certfile DeveloperIDG2CA.pem \
     -name "Developer ID Application" \
     -keypbe PBE-SHA1-3DES -certpbe PBE-SHA1-3DES -macalg sha1 \
     -out DeveloperID.p12
   ```

   `openssl` asks for the export password; that is `APPLE_CERTIFICATE_PASSWORD`. Keep the `-keypbe`, `-certpbe` and `-macalg` options: the macOS `security import` command on the runner cannot read the default OpenSSL 3 encryption.

5. Print the identity string:

   ```bash
   openssl x509 -in developer_id.pem -noout -subject -nameopt multiline,-esc_msb,utf8 | grep commonName
   ```

   The common name, for example `Developer ID Application: Example Inc (TEAMID1234)`, is `APPLE_CODESIGN_IDENTITY`.

On a Mac you can do steps 1–4 with Keychain Access instead: Certificate Assistant → Request a Certificate From a Certificate Authority → Saved to disk, upload that request, install the downloaded `.cer`, and export it from My Certificates as a `.p12`. `security find-identity -v -p codesigning` prints the identity string.

A team can hold only a few Developer ID Application certificates at a time. Once the secrets are set, keep `developer_id.key` and `DeveloperID.p12` in the team's password manager and delete the copies on your disk.

#### 2. App Store Connect API key

1. Sign in to `https://appstoreconnect.apple.com` and open Users and Access → Integrations → App Store Connect API → Team Keys. The first time, the Account Holder has to request API access.
2. Click `+` (Generate API Key). Name it, for example `mistermorph-notarize`, and give it the **Developer** role. The iPhone app's TestFlight upload uses a separate App Manager key ([iOS Release](ios_release.md), Part 5).
3. Download the key, `AuthKey_<KEY ID>.p8`. Apple offers the download only once.
4. Copy the **Key ID** from the key's row and the **Issuer ID** shown above the table.
5. On a Mac you can check the key with `xcrun notarytool history --key AuthKey_ABCD123456.p8 --key-id ABCD123456 --issuer <issuer id>`. Without a Mac, the first tagged release checks it; an authentication error from `notarytool` means the key, ID or issuer is wrong.

The API key is tied to the team, not to one person's Apple ID, so it keeps working when people leave or change their passwords. Keep the `.p8` in the team's password manager.

### GitHub Secrets

The release workflow expects these secrets for the macOS DMG job and the CLI job:

- `APPLE_CERTIFICATE_BASE64`: base64-encoded `.p12` containing the Developer ID Application certificate and private key
- `APPLE_CERTIFICATE_PASSWORD`: password for the `.p12`
- `APPLE_CODESIGN_IDENTITY`: full identity, for example `Developer ID Application: Example Inc (TEAMID1234)`
- `APPLE_API_KEY_BASE64`: base64-encoded App Store Connect API key (`AuthKey_<key id>.p8`) used by `notarytool`
- `APPLE_API_KEY_ID`: the API key's ID
- `APPLE_API_ISSUER_ID`: the issuer ID shown on the App Store Connect API keys page

Set them with the GitHub CLI. If your GitHub organization builds multiple macOS or iOS apps under the same Apple Developer Team, store these six team-wide secrets as **organization secrets** scoped to the release repositories (see [Organization vs. Repository Secrets](#organization-vs-repository-secrets)):

```bash
ORG=<your-org>
REPOS="mistermorph,mistermorph-pro"

base64 -w0 DeveloperID.p12 | gh secret set APPLE_CERTIFICATE_BASE64 --org "$ORG" --repos "$REPOS"
gh secret set APPLE_CERTIFICATE_PASSWORD --org "$ORG" --repos "$REPOS"
gh secret set APPLE_CODESIGN_IDENTITY --org "$ORG" --repos "$REPOS" --body "Developer ID Application: Example Inc (TEAMID1234)"
base64 -w0 AuthKey_ABCD123456.p8 | gh secret set APPLE_API_KEY_BASE64 --org "$ORG" --repos "$REPOS"
gh secret set APPLE_API_KEY_ID --org "$ORG" --repos "$REPOS" --body ABCD123456
gh secret set APPLE_API_ISSUER_ID --org "$ORG" --repos "$REPOS" --body <issuer id>
```

(To set them on a single repository instead—for example on a private repository in a GitHub Free organization, where organization secrets are available only to public repositories—omit `--org` and `--repos` from the repository checkout.)

`gh secret set` without `--body` prompts for the value, which keeps the password out of shell history. On macOS, use `base64 -i <file>` instead of `base64 -w0 <file>`.

### Replacing the Certificate or Key

Update the secrets, then push a tag and check that both the CLI and the DMG release jobs pass.

- Old API key: revoke it in App Store Connect once a release has passed.
- Old Developer ID certificate: let it expire. Do not revoke it unless its private key leaked. Revoking a Developer ID certificate can stop Gatekeeper from opening software already signed with it, which includes past releases on users' machines.
- Old Apple ID app-specific password: revoke it at `https://account.apple.com` → Sign-In and Security → App-Specific Passwords. The workflow no longer uses it.

Do not commit certificates, passwords, private keys, keychain files, or local export paths.

### CI Flow

The tag release workflow does this on the macOS runner:

1. Builds the desktop binary.
2. Builds the bundled backend binary.
3. Runs `scripts/macos-signing-setup.sh`, which checks that all macOS signing secrets exist, imports the `.p12` into a temporary keychain, checks that `APPLE_CODESIGN_IDENTITY` is in it, and writes the API key to a temporary file.
4. Signs the bundled backend with `codesign --options runtime --timestamp`.
5. Signs the desktop app binary with `codesign --options runtime --timestamp`.
6. Signs the `.app` bundle.
7. Verifies the `.app` signature.
8. Creates the DMG.
9. Signs the DMG.
10. Submits the DMG to Apple with `scripts/macos-notarize.sh` (`xcrun notarytool submit --wait` with the API key), and prints the notarization log if Apple rejects it.
11. Staples the notarization ticket to the DMG and the `.app`.
12. Uploads the release assets.

The packaging script is:

```bash
desktop/nsh/packaging/package-darwin.sh
```

If `CODESIGN_IDENTITY` is not set, the script uses ad hoc signing for local test distribution. Ad hoc builds are not release builds and may require testers to manually bypass Gatekeeper.

### Verification

Useful checks on macOS:

```bash
codesign --verify --deep --strict --verbose=2 MrMorph.app
spctl --assess --type execute --verbose MrMorph.app
xcrun stapler validate MrMorph.app
xcrun stapler validate MrMorph-darwin-arm64.dmg
```

### macOS CLI

GoReleaser builds the CLI archives on a macOS runner. After each darwin binary is built, the post-build hook `scripts/macos-sign-cli.sh`:

1. Signs `morph` with `codesign --options runtime --timestamp`.
2. Zips it and submits it with `scripts/macos-notarize.sh`.

The archives and `checksums.txt` are made after the hook, so they contain the signed binary. A bare binary cannot hold a stapled ticket; Gatekeeper fetches the notarization online the first time the binary runs. Tag releases set `REQUIRE_MACOS_SIGNING=true`, so a release without a signing identity fails. Snapshot builds leave the binaries with the Go linker's ad hoc signature.

The macOS desktop job also runs the signing hook on the standalone
`morph-plugin-compiler` before archiving it and generating its SHA256 file.

The tests run in a separate Linux job before GoReleaser.

Check a downloaded CLI with:

```bash
codesign --verify --strict --verbose=2 morph
spctl --assess --type install --verbose morph
```

### Troubleshooting

Use `notarytool log` when notarization fails. Most failures are caused by a missing hardened runtime signature, an unsigned nested executable, a wrong Developer ID certificate type, or a broken timestamp.

## Windows

Windows does not have Gatekeeper. The relevant systems are Microsoft Defender SmartScreen and Smart App Control.

Unsigned downloads are treated as higher risk. Signed downloads show a verified publisher, and signed binaries are less likely to be blocked by strict policy. A new signed file can still show a SmartScreen warning until that file hash gains reputation.

### What Must Be Signed

Sign every shipped Windows executable before packaging:

- `dist/MrMorph.exe`
- `dist/morph.exe`

If we later produce an MSI, MSIX, or NSIS installer, sign the installer after it is built. Keep the inner executables signed as well.

Always timestamp signatures. Timestamping keeps an already-signed release valid after the signing certificate expires.

### Current PFX Path

The release workflow contains a PFX-based `signtool` step for Windows.

It expects:

- `WINDOWS_CERTIFICATE_BASE64`: base64-encoded `.pfx` or `.p12` code signing certificate with private key
- `WINDOWS_CERTIFICATE_PASSWORD`: password for the certificate file

That path is acceptable if we already have a traditional code signing certificate. It is less convenient for CI because the private key is exported into GitHub Actions secrets.

### Recommended Trusted Signing Path

For new setup, prefer Microsoft Trusted Signing, also called Azure Artifact Signing in current Microsoft docs.

The account owner must prepare these Azure resources:

- Microsoft Entra tenant
- Trusted Signing account
- identity validation
- Public Trust certificate profile
- GitHub Actions identity with the certificate profile signer role

Use OpenID Connect for GitHub Actions when possible. Client-secret auth also works, but it adds another long-lived secret.

Recommended GitHub variables or secrets:

- `AZURE_TENANT_ID`
- `AZURE_CLIENT_ID`
- `AZURE_CLIENT_SECRET` only if not using OIDC
- `AZURE_TRUSTED_SIGNING_ENDPOINT`, for example `https://eus.codesigning.azure.net/`
- `AZURE_TRUSTED_SIGNING_ACCOUNT_NAME`
- `AZURE_TRUSTED_SIGNING_CERTIFICATE_PROFILE_NAME`

The CI step should run on a Windows runner after both Windows executables are built and before the zip is created. It should sign both `.exe` files with:

- file digest: `SHA256`
- timestamp URL: `http://timestamp.acs.microsoft.com`
- timestamp digest: `SHA256`

The GitHub Actions job also needs:

```yaml
permissions:
  contents: write
  id-token: write
```

`id-token: write` is only required for OIDC. It is not needed for the existing PFX flow.

### Verification

Useful checks on Windows:

```powershell
Get-AuthenticodeSignature .\dist\MrMorph.exe
Get-AuthenticodeSignature .\dist\morph.exe
signtool verify /pa /v .\dist\MrMorph.exe
signtool verify /pa /v .\dist\morph.exe
```

Expected result:

- status is valid
- signer is the expected publisher
- timestamp exists

SmartScreen reputation is separate from signature validity. A valid signature can still show an early-download reputation prompt for new releases.

## Organization vs. Repository Secrets

When the same GitHub organization ships several macOS, iOS, or desktop apps under one publisher identity, split Actions secrets between organization and repository scope by blast radius and lifecycle:

| Secret(s) | Recommended Scope | Why |
| --- | --- | --- |
| `APPLE_CERTIFICATE_BASE64`, `APPLE_CERTIFICATE_PASSWORD`, `APPLE_CODESIGN_IDENTITY` | **Organization** (`Selected repositories`) | Developer ID Application certificates belong to the Apple Developer Team, not a single Bundle ID. Rotating once at the org updates every macOS app. |
| `APPLE_API_ISSUER_ID`, `APPLE_API_KEY_BASE64`, `APPLE_API_KEY_ID` | **Organization** (`Selected repositories`) | Team-wide App Store Connect notarization credentials (`notarytool`). |
| `IOS_CERTIFICATE_BASE64`, `IOS_CERTIFICATE_PASSWORD`, `IOS_CODESIGN_IDENTITY` | **Organization** (`Selected repositories`) | Apple Distribution certificates are team-wide across iOS and Mac App Store apps (and Apple caps how many Distribution certificates a team can hold). |
| `IOS_API_KEY_BASE64`, `IOS_API_KEY_ID` | **Organization** (or **Repository** for strict per-app isolation) | Shareable across apps when the App Store Connect key has All Apps access; keep in the repository only if you mint an app-scoped key per repository. |
| `ES_USERNAME`, `ES_PASSWORD`, `ES_CREDENTIAL_ID`, `ES_TOTP_SECRET` | **Organization** (`Selected repositories`) | Publisher-wide Windows Authenticode / eSigner signing credentials. |
| `CF_ACCOUNT_ID` | **Organization** | Shared Cloudflare account identifier. |
| `IOS_PROVISIONING_PROFILE_BASE64`, `IOS_APP_STORE_APP_ID` | **Repository** (per app) | Bound to one app's Bundle ID, entitlements, and numeric App Store Connect record. |
| `UPDATE_SIGNING_KEY` | **Repository** (per app) | Auto-update Ed25519 private key; keep separate trust chains per product. |
| `R2_BUCKET`, `R2_PUBLIC_BASE_URL`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | **Repository** (prefer bucket-scoped tokens) | Prevents one app's release script from overwriting another app's bucket artifacts. |
| `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `PLAY_SERVICE_ACCOUNT_JSON` | **Repository** (per app) | Android upload keys are permanently tied to a single application package on Google Play. |

Migration notes:

- **Repository access:** Always set organization secrets to **Selected repositories** (`gh secret set <NAME> --org <ORG> --repos repo-a,repo-b`), never **All repositories**, so experimental or untrusted workflows cannot read signing keys.
- **GitHub plan caveat:** On **GitHub Free** organizations, organization secrets are exposed only to **public** repositories; private repositories require a GitHub Team or Enterprise organization plan (otherwise keep the secrets on the private repository).
- **Zero-downtime cutover:** A repository secret overrides an organization secret with the same name. Add the organization secrets first, verify a build on a new or migrated repository, and then remove the duplicate repository-level secrets with `gh secret delete <NAME>`.

## Operator Checklist

Before enabling release signing:

- macOS Developer ID certificate exists and can be exported with the private key (see [Required Apple Setup](#required-apple-setup)).
- The App Store Connect API key is stored in GitHub Secrets.
- Windows signing path is chosen: PFX or Trusted Signing.
- Windows executables are signed before the zip is created.
- No signing key material is committed to the repository.
- A tagged release has been tested on a clean machine for each signed OS.

## References

- [Apple Developer: Create Developer ID certificates](https://developer.apple.com/help/account/create-certificates/create-developer-id-certificates/)
- [Apple Developer: Notarizing macOS software before distribution](https://developer.apple.com/documentation/security/notarizing-macos-software-before-distribution)
- [Microsoft Learn: SmartScreen reputation for Windows app developers](https://learn.microsoft.com/windows/apps/package-and-deploy/smartscreen-reputation)
- [Microsoft Learn: Artifact Signing quickstart](https://learn.microsoft.com/azure/trusted-signing/quickstart)
- [Microsoft Learn: Set up signing integrations to use Artifact Signing](https://learn.microsoft.com/azure/trusted-signing/how-to-signing-integrations)
- [Azure Trusted Signing GitHub Action](https://github.com/Azure/trusted-signing-action)
