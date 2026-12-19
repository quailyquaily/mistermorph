# Android Release: Google Play

This guide takes the Android app, **Morph**, to Google Play: internal testers first, then everyone. Every release tag already publishes the same app as `MrMorph-android.apk` on GitHub. Google Play takes an App Bundle (`.aab`) instead. Each tag now builds that too, and once the app exists on Play it uploads it to internal testing by itself (Part 10).

The app is the Console as a client of a `morph console serve` running somewhere else, as on iOS ([iOS Release](ios_release.md)). Users enter their server's address on the login page.

How the pieces fit:

| Piece | What it does |
| --- | --- |
| `web/console-nsh/scripts/build-android.sh` | Builds the app in two flavors: standalone APK (default `--format apk`, keeps in-app APK update checks and downloads) and Google Play compliant (`--store play`, enabled by default for `--format aab`, bakes `BuildDistribution.STORE = "play"` at compile time so no APK download is ever checked or offered). `--keystore` and `--key-alias` sign it (password in `NSH_KEYSTORE_PASSWORD`). `VERSION` sets the version name and the version code. |
| `web/console-nsh/nsh.json` | The package name, `id`: `com.mistermorph.console`. Play never lets it change after the first upload. |
| `.github/workflows/release.yml` (job `android-app`) | On every `v*` tag, builds the APK with the release keystore and attaches it to the release. |
| `.github/workflows/build_android_play.yml` (job `android-play`) | On every `v*` tag (called by `release.yml`), or by hand from **Actions**: builds `MrMorph.aab` with the same keystore, keeps it as the run's artifact for 7 days, and uploads it to a Play track. A failure here never holds back the APK. |
| `web/console-nsh/scripts/play-upload.mjs` | The upload: one Google Play Developer API edit that uploads the bundle, releases it on the track with notes, and commits. Tested against a fake API in `play-upload.test.mjs`. |
| `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` | The release keystore's secrets, set since November 2026. Every published APK and bundle is signed with this key. |
| `PLAY_SERVICE_ACCOUNT_JSON` | The key of the Google Cloud service account that uploads to Play (Part 10). Not set yet: until it is, the bundle is built and nothing is uploaded. |
| `design/brand/generator/platforms.py` | The app's icons; [Google Play Listing](android_play_listing.md) says how to make the store icon from them. |

Before you start, check you have:

- [ ] Your company's D-U-N-S number, the same one the Apple Developer Program verified
- [ ] A Google account for the company, which becomes the Play Console account's owner
- [ ] A credit card for the one-time US$25 registration fee
- [ ] A copy of the release keystore and its password, which you can read with `keytool`
- [ ] A JDK (`javac`; a JDK 21 works), Node, nsh 0.10.1 and the Android SDK with `platforms;android-35`, `platforms;android-36` and build tools, to build the App Bundle (Part 4)
- [ ] An Android phone for testing
- [ ] A `morph console serve` reachable over **https** that the reviewers can log in to, the same one App Review uses ([iOS Release](ios_release.md), Part 10)

## Part 1: What the app needs before its first upload

Items 1 and 2 are done; 3 and 4 are yours. Each one blocks the first upload or is likely to fail review.

1. **Target Android 16 (API level 36): done.** Play takes a new app, and each update, only when it targets API level 36 or higher. `web/console-nsh/nsh.json` sets `"android": { "targetSdk": 36 }`, which nsh 0.8.0 reads, and both Android jobs install `platforms;android-36`. On an Android 16 emulator (gesture navigation), the Back key and the edge swipe close an open topic, the More menu and a settings section; Back on Topics leaves the app; the pages clear the status and navigation bars in portrait and landscape. Still to check on a real phone and, if you have one, a tablet or foldable, where Android 16 ignores an app's orientation lock (Part 7).
2. **Dedicated Google Play compliant build (no in-app APK updates): done.** Google Play's Device and Network Abuse policy doesn't allow an app distributed on Play to update itself any other way than through Play—and Play's review / pre-launch test harness often installs split APKs from the `.aab` via `bundletool` rather than `com.android.vending`, so a runtime-only installer check is not enough. `build-android.sh --store play` (automatically enabled by `--format aab` and in `build_android_play.yml`) bakes `BuildDistribution.STORE = "play"` into `classes.dex` at compile time so `morph.shell.info` unconditionally reports `store: "play"`. Settings → System → Updates then shows the app's version and "Google Play updates this app.", looks up no APK and offers no download—including during Play review and on `adb install` of a `--store play` APK. The standalone GitHub release APK (`release.yml`, default `--store none`) keeps full in-app APK update checks and downloads.
3. **Reporting AI content: decide.** Play's AI-Generated Content policy asks apps that generate content with AI to let users report or flag offensive content without leaving the app. Morph shows what the user's own agent writes with the models the user chose, so the policy may or may not be applied to it. A **Report** action on an agent's reply, which opens an email to you with the reply's text, would answer it either way. Decide before you submit; without it, expect the question in review.
4. **A privacy policy page.** Play asks for its URL in the store listing and the Data safety form. There is none yet ([iOS App Store Listing](ios_app_store_listing.md) has the same gap). It should say that the app sends what users type, speak, photograph and save only to the server they sign in to, and nothing to you; that it has no analytics and no ads; and how to reach you.

## Part 2: Create the developer account

1. Open [play.google.com/console/signup](https://play.google.com/console/signup), signed in with the company's Google account.
2. Choose **An organization or business**. A personal account would have to run a closed test with at least 12 testers for 14 days before the app can go to production; an organization account doesn't. It does need the D-U-N-S number, and Google makes no exception for that.
3. Fill in the organization's details:
   - **D-U-N-S number**: the one Apple verified
   - **Legal name and address**: exactly as in the D-U-N-S record, in the same Latin letters Apple shows for your membership (`ARCH Inc. (Japan)`, see [iOS Release](ios_release.md), Part 4). Play compares them with the payments profile created during sign-up; if they differ, you get 28 days to fix it, and after that the account and its apps are removed.
   - **Website**, and a **contact person** with an email and a phone number. Play sends codes to both.
   - **Developer name**: the name under the app's name on Google Play, for example `ARCH Inc.`
4. Pay the US$25 fee.
5. Wait for verification. Play asks for documents if it can't match the organization from the D-U-N-S record; it usually takes a few days.

Two more settings live in the account, not in the app:

- **Trader status** for the EU's Digital Services Act: a company is a trader. Play shows a trader's contact details to users in the EU, so use business ones.
- **Android developer verification**: from 2027 Android lets users install only apps registered to a verified developer, on certified devices worldwide (it began in Brazil, Indonesia, Singapore and Thailand in September 2026). Play registers apps it distributes by itself once the account is verified. Check in the Play Console that the app's package name and its signing key are registered, so that the APK from GitHub, signed with the same key, keeps installing.

## Part 3: Choose the signing keys (quantum-ready hybrid v3.2)

Google Play App Signing separates the **app signing key** (which Play holds in cloud HSMs to sign what users install) from your **upload key** (which signs `MrMorph.aab` on upload):

1. **Google Play channel (App Bundle):** When you upload the first bundle in **Internal testing** (Part 7), keep the default **Use Google-generated key**. Google Play automatically provisions a quantum-ready **APK Signature Scheme v3.2** hybrid signing key (`RSA 4096 + ML-DSA-65`) for Play installs.
2. **GitHub standalone channel (`MrMorph-android.apk`):** The standalone APK keeps in-app APK updates (whereas the Play bundle sets `BuildDistribution.STORE = "play"`), so the two channels are already distinct. To sign the GitHub APK with quantum-ready **v3.2 hybrid PQC (`RSA 4096 + ML-DSA-65`)** while allowing existing `RSA 2048` APK installs to upgrade in place without uninstalling, append two companion entries to `release.keystore` with a JDK 24+ `keytool`:
   - `<ANDROID_KEY_ALIAS>-hybrid-rsa4096` (`RSA`, `4096` bits) — also used automatically by `build-android.sh --format aab` as Play's 4096-bit upload key
   - `<ANDROID_KEY_ALIAS>-hybrid-mldsa65` (`ML-DSA-65`, FIPS 204)

   When both companion aliases are present in `release.keystore`, `build-android.sh` (using JDK 25 and Android SDK `build-tools;37.0.0`) deterministically generates the `SigningCertificateLineage` proofs from `<ANDROID_KEY_ALIAS>` via `apksigner rotate`, signs the APK with `v2` + `v3` + `v3.2` hybrid (`RSA 4096 + ML-DSA-65`), and verifies both `v3` and `v3.2` signatures. Only `ANDROID_KEYSTORE_BASE64` needs to be updated when adding the two companion entries; `ANDROID_KEY_ALIAS` and `ANDROID_KEYSTORE_PASSWORD` stay unchanged.

## Part 4: Build the App Bundle

Build it on your machine from a checkout that has the changes in Part 1:

```bash
export JAVA_HOME=<your JDK>           # a JDK, not just a JRE: the build compiles the app's Java
export ANDROID_HOME=<your Android SDK>
VERSION=0.3.188 NSH_KEYSTORE_PASSWORD='<password>' \
  web/console-nsh/scripts/build-android.sh --format aab --store play \
  --keystore release.keystore --key-alias "<ANDROID_KEY_ALIAS>" \
  --out MrMorph.aab
```

- **The version.** `VERSION` is the latest released version. The version code comes from it: major × 1,000,000 + minor × 1,000 + patch, so `0.3.188` is 3188. Play takes each version code once, and only a higher one than the last it published. The GitHub APK uses the same codes, so a phone with the APK sees the Play version as an update when it is newer.
- **The signature.** Without `--keystore` the build signs with the debug key, and Play refuses the bundle.
- **What to expect.** It packages `arm64-v8a` and `armeabi-v7a`. A trial bundle of 0.3.188 was about 90 MB, against 45 MB for the APK; Play delivers each phone only what it needs.

You don't have to build it yourself: every tag's `android-play` job builds the same bundle, signed with the release keystore. Download it from the run's page on GitHub (**Actions** → the tag's **Release** run → **Artifacts** → `MrMorph-aab`), or run **Build Android App for Google Play** by hand with a version and **Upload to Google Play** off.

## Part 5: Create the app in the Play Console

1. In the [Play Console](https://play.google.com/console), click **Create app**.
2. Fill in:
   - **App name**: `Morph - AI Agent`, the same as on the App Store. It can be up to 30 characters. The name under the icon on the phone stays **Morph**, because it comes from the build.
   - **Default language**: English (United States)
   - **App or game**: App
   - **Free or paid**: Free. A free app can never be made paid later.
3. Accept the declarations (the Developer Program Policies and US export laws), and click **Create app**.

## Part 6: Set up the app

The app's **Dashboard** lists the tasks Play needs before a release. The text to paste, and the answers, are in [Google Play Listing](android_play_listing.md):

- **Privacy policy**: the page from Part 1, item 4
- **App access**: some functionality is restricted; give the reviewers the demo server's address and password
- **Ads**: No
- **Content rating**: the questionnaire
- **Target audience**: 18 and over, which keeps the app out of the Families policy
- **Data safety**: what the app sends off the phone, and where
- **Government apps**, **Financial features**, **Health**, **News apps**: No
- **Advertising ID**: the app doesn't use it
- **Store settings**: category and contact details
- **Main store listing**: name, descriptions, icon, feature graphic and screenshots

## Part 7: Test with your team (internal testing)

Internal testing reaches up to 100 testers you name, in minutes, without review.

1. Go to **Test and release** → **Testing** → **Internal testing** → **Testers**. Create an email list with your testers' Google accounts, and save.
2. Click **Create new release**. The first time, the page asks about app signing: do Part 3, step 2.
3. Upload `MrMorph.aab` (Part 4). This first one has to be by hand: Play takes uploads from the API only after it. If Play refuses it, see Troubleshooting.
4. **Release name** fills itself from the version name. **Release notes**: a line, or a link to the release on GitHub.
5. Click **Next**, then **Save and publish**.
6. Copy the **join on the web** link from the **Testers** tab and send it to the testers. They accept on the web page, then install Morph from Google Play on their phones.

Check on a real phone, at least:

- [ ] Logging in to your server, over https and over plain http on the local network
- [ ] Chat, topics, todos and settings
- [ ] Back, in an open topic, a settings section and a dialog, with gesture navigation and with the buttons: on API level 36 Android shows predictive back and may not hand Back to the app as before
- [ ] The pages clear the status bar and the navigation bar, in portrait and landscape
- [ ] On a tablet or a foldable, if you have one: the app rotates and resizes
- [ ] Voice input, task notifications and saving a file
- [ ] Settings → System → Updates offers no APK (Part 1, item 2)
- [ ] An earlier `MrMorph-android.apk` updates to the Play build without losing its saved servers (only true if Part 3 used the release key)

## Part 8: Release to everyone (production)

1. Go to **Test and release** → **Production** → **Countries / regions**, and add the countries.
2. Turn on **Managed publishing** (on the **Publishing overview** page) for the first release, so that the app goes live only when you press **Publish** after it is approved.
3. On **Production** → **Releases**, click **Create new release**, add the bundle already in internal testing (**Add from library**), write the release notes, then **Next** and **Save**.
4. On **Publishing overview**, click **Send changes for review**.

The first review of a new app from a new account takes longer than later ones, often several days. If it's rejected, the email and the **Policy status** page name the policy. Fix it, upload a new bundle (new version), and send it again.

## Part 9: Each later release

With Part 10 set up:

1. Push the `v*` tag as usual. The `android-app` job publishes the APK; the `android-play` job builds the bundle and puts it on **Internal testing**, with release notes linking the GitHub release. Testers get it within minutes.
2. Check it on a phone.
3. In the Play Console, go to **Internal testing**, click **Promote release** → **Production**, and send it for review on **Publishing overview**.

Production stays a press in the Play Console on purpose: it goes to everyone, and a review can take days.

Without Part 10, take the bundle from the run's artifacts (Part 4) and upload it to **Internal testing** by hand, then promote it the same way.

## Part 10: Upload each tag automatically

The `android-play` job uploads with a **service account**: a Google Cloud identity with a key, which you invite into the Play Console with the right to release to testing tracks, and nothing else. Do this after the first bundle is on Play (Part 7).

1. **A Google Cloud project.** In the [Google Cloud console](https://console.cloud.google.com/), signed in with the company's Google account, create a project (for example `morph-play`), or pick one the company already has.
2. **Turn on the API.** In that project, go to **APIs & Services** → **Library**, find **Google Play Android Developer API**, and click **Enable**.
3. **Create the service account.** Go to **IAM & Admin** → **Service accounts** → **Create service account**. Name it `play-upload`, skip the optional roles and users, and click **Done**. Copy its email, `play-upload@<project>.iam.gserviceaccount.com`.
4. **Make its key.** Open the service account → **Keys** → **Add key** → **Create new key** → **JSON**. The browser downloads a `.json` file. It signs in as the service account: treat it like a password.
5. **Invite it into the Play Console.** In the [Play Console](https://play.google.com/console), go to **Users and permissions** → **Invite new users**, and paste the service account's email. Under **App permissions**, add Morph and tick **Release apps to testing tracks** (it includes viewing the app). Leave the account permissions empty. Click **Invite user**; a service account needs no acceptance.
6. **Give the key to GitHub, then delete the file.**

   ```bash
   gh secret set PLAY_SERVICE_ACCOUNT_JSON --repo quailyquaily/mistermorph < ~/Downloads/<project>-<id>.json
   rm ~/Downloads/<project>-<id>.json
   ```

7. **Try it.** In GitHub, go to **Actions** → **Build Android App for Google Play** → **Run workflow**, with the version of the last tag. If Play already has that version code, the run warns "Google Play already has version code …" and changes nothing: that also proves the sign-in and the permission work. Otherwise the version appears under **Internal testing**.

From then on every tag uploads by itself. The job writes a warning on the run's summary page, not a failure, when Play already has the version code (a rerun), when the app is still a draft on Play (the release is then saved as a draft, to roll out in the Play Console), or when Play didn't send changes for review automatically.

To upload to another track, run the workflow by hand with **Play track** set to `alpha`, `beta` or a closed track's name. The tag's run always uses `internal`.

To stop the uploads, delete the secret (`gh secret delete PLAY_SERVICE_ACCOUNT_JSON`), or remove the service account in **Users and permissions**. To replace the key, add a new one on the service account, set the secret again, and delete the old key in Google Cloud.

Renewals:

| Item | When | How |
| --- | --- | --- |
| Target API level | Every year: Play raises it each August | Raise `android.targetSdk` in `nsh.json` and the platform in both Android jobs (`release.yml` and `build_android_play.yml`), then test (Part 7) |
| Developer account | No renewal fee | Keep the contact details and the payments profile's name and address matching the D-U-N-S record |
| Upload key | If it's lost or leaks | Ask for an upload key reset in **App signing**. The app signing key can't be replaced the same way, which is why it should be kept safe |
| Service account key | If it leaks, or when you choose to | Part 10, the last paragraph. The key doesn't expire by itself |

## Known gaps

The app had never been submitted to Google Play when this guide was written.

- **Target API level 36** has run on an Android 16 emulator, not yet on a real phone or a tablet (Part 1, item 1).
- **The upload** (`play-upload.mjs`) is tested against a fake API only: the first real run is Part 10, step 7.
- **Permissions**: the app asks for the microphone (voice input), the camera (the QR scanner on the login page) and notifications. None of them needs a declaration form of its own on Play. Recordings leave the phone (they go to the server to be transcribed) and the Data safety form lists them; the scanner's camera frames never leave it.
- **Plain `http://` servers**: the app allows cleartext traffic, because users' servers often run on their local network without TLS. Play allows it, but the Data safety form must then say that data isn't always encrypted in transit.

## Troubleshooting

| Message | Where | Cause | Fix |
| --- | --- | --- | --- |
| "You uploaded an APK or Android App Bundle that was signed in debug mode" | Upload | Built without `--keystore` | Part 4 |
| "Version code 3188 has already been used" | Upload | That version was uploaded already | Build with a newer version (Part 4) |
| "Your app currently targets API level 35 …" | Upload or Publishing overview | Built from a checkout before `android.targetSdk` was 36 | Build from the current one (Part 1, item 1) |
| "Your Android App Bundle is signed with the wrong key" | Upload | Not signed with the upload key Play has | Sign with the release keystore (Part 3) |
| `a JDK is needed for the phone app's native part: javac not found` | `build-android.sh` | No JDK, or only a JRE | Set `JAVA_HOME` to a JDK |
| `Android SDK not found: set ANDROID_HOME` | `build-android.sh` | The SDK isn't where the script looks | Set `ANDROID_HOME` |
| `Google refused the service account's sign-in: invalid_grant` | `android-play` job | The key was deleted in Google Cloud, or the secret holds something else | Make a new key and set the secret again (Part 10, steps 4 and 6) |
| `HTTP 403: The caller does not have permission` | `android-play` job | The service account isn't invited, lacks **Release apps to testing tracks**, or was invited minutes ago | Check Part 10, step 5. A new invitation can take up to a day to work; run the workflow again later |
| `HTTP 404: Package not found: com.mistermorph.console` | `android-play` job | The app doesn't exist on Play yet, or no bundle was uploaded by hand | Parts 5 and 7 first |
| `HTTP 403: Google Play Android Developer API has not been used in project …` | `android-play` job | The API is off in the service account's project | Part 10, step 2 |
| `the bundle is version code …, not …` | `android-play` job | The bundle was built with another `VERSION` | Run the workflow with the version you meant |
| Rejected under Device and Network Abuse | Review | The app offers the APK download | Part 1, item 2 |
| Rejected under AI-Generated Content | Review | No way to report a reply | Part 1, item 3 |
| Rejected because the reviewer couldn't sign in | Review | App access has no working demo server | Part 6, **App access** |
