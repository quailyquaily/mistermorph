# FT351 iOS Share Extension signing probe

Run **Build iOS App** manually with **Build and verify the FT351 share extension** selected.
The probe skips TestFlight upload and external submission even if both boxes are checked.
Tagged releases and ordinary builds keep the standard app without the extension.

```sh
gh workflow run build_ios.yml --ref master -f version=0.3.229 -f share_probe=true -f upload=false -f submit=false
```

## Signing

Assign both explicit App IDs to the App Group `group.com.mistermorph.console`.
Generate an App Store Connect profile for each using the same Apple Distribution certificate.
Store the Base64-encoded profiles in repository secrets.

| Bundle ID | Secret |
| --- | --- |
| `com.mistermorph.console` | `IOS_PROVISIONING_PROFILE_BASE64` |
| `com.mistermorph.console.share` | `IOS_SHARE_PROVISIONING_PROFILE_BASE64` |

The job compiles the Swift extension, adds the extension and group entitlements to the
runner's copy of `nsh.json`, and passes both profiles to nsh. The build checks the signatures
and [verifies](probe/verify.py) the embedded profiles, identifiers, team, App Group, versions
and activation rules before uploading the Morph-ios artifact.

## Evidence and remaining checks

[The signed probe build](https://github.com/quailyquaily/mistermorph/actions/runs/52978855506/job/164032783387)
at `730acde56` passed these checks for version 0.3.229 (3229). It included
`PlugIns/MorphShareProbe.appex`. No build was sent to TestFlight.

The extension writes UTF-8 text and subject under `shared/<id>/` in the shared container.
It writes `ready` last. The app still needs a native reader for `morph.share.pending`
and `morph.share.release`. Before FT352, verify installation, the URL and text share sheet
entries, and a read through the app's host bridge after the user returns to Morph.
Check that the draft stays unsent and that reactivation does not duplicate it.
