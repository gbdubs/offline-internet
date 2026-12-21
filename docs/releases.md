# Releasing Ark from a Mac

One deployment Mac builds, signs and publishes Ark. Development Macs need
only the normal [build tools](../README.md#building). The release uses Ark's
existing update ZIP, catalog and signed manifest so installed copies can use
Care & Updates. The disk image is for people installing Ark by hand.

## Before the first release

Use the Apple Developer team that owns Pharos. Create fresh credentials for
each row. Never copy a Pharos key, password, token, profile or keychain.

| Purpose | Ark credential | Where it lives |
| --- | --- | --- |
| Sign the app, its helpers and DMG | New Developer ID Application certificate and RSA private key | Ark release keychain, selected by certificate fingerprint |
| Submit to Apple | Fresh notarization credential | `ark-release` notarytool profile in that keychain |
| Authenticate updates | New Ed25519 key | `software.ark.release.ed25519`, account `ark`, in that keychain |
| Create tags and releases | Fine-grained GitHub token limited to `gbdubs/offline-internet` | `software.ark.release.github`, account `ark`, in that keychain |

The team ID and developer name are shared. Apple allows [up to five Developer
ID Application certificates](https://developer.apple.com/help/account/certificates/create-developer-id-certificates/).
They sign software for the team. A separate certificate allows independent
key custody and rotation but cannot restrict signing to one bundle ID.
[App Store Connect team keys](https://developer.apple.com/help/app-store-connect/get-started/app-store-connect-api)
also cover the team. Separate Apple teams would be needed for independent
team authority. Use a separate macOS user or deployment Mac as well if the
projects must be isolated from processes running as the other project's user.

### 1. Generate the keys on the deployment Mac

Use a trusted checkout with Python 3.9 or newer, Go and Apple's Command Line
Tools including `notarytool`. Run this **once**, before committing the public key.

```sh
scripts/release.py init
```

Choose a unique password in the macOS prompt. Save it in the release
administrators' password manager. Setup creates
`~/Library/Keychains/ark-release.keychain-db`, locks it on sleep or after
four hours of inactivity and removes it from the default search list.
It creates two independent keys, leaves them in the locked keychain and writes
two public files.

* Upload `~/Library/Application Support/Ark Release/Ark.certSigningRequest`
  to Apple in the next step. Keep it on this Mac.
* Review and commit `release/public-key.txt`. This is the only generated file
  that belongs in Git. Merge it with the release tooling before publishing.

Keep private files completely outside the checkout. Workshop includes a
snapshot of Ark's source **inside every app**, including a copy of the public
key. Review that distribution decision before offering public downloads.

### 2. Issue and install the certificate

As the team's Account Holder, open [Certificates](https://developer.apple.com/account/resources/certificates/list),
choose **+**, then **Developer ID Application**. Use the new Ark request
and download the resulting `.cer`. Leave the Pharos certificate in place.
If the team is at its certificate limit, stop and review the inventory.

```sh
scripts/release.py certificate ~/Downloads/developerID_application.cer
```

Use the actual download path. This checks the certificate against Ark's
request, imports it into the dedicated keychain and pins its exact fingerprint
in `~/Library/Application Support/Ark Release/developer-id.sha1`. The fingerprint
is the identifier used by `codesign`. If macOS asks for key access, authorize
only `/usr/bin/codesign` on the Ark signing key. Avoid blanket access. The
first use may need additional key access prompts.

### 3. Configure Apple and GitHub in your own Terminal

```sh
scripts/release.py notary
scripts/release.py github
```

* For Apple, use a [new app-specific password](https://support.apple.com/en-us/102654)
  labeled for Ark with the same team ID, or a fresh App Store Connect API key
  for Ark with the minimum role needed for notarization. Enter the credentials
  at Apple's [notarytool prompt](https://developer.apple.com/documentation/security/customizing-the-notarization-workflow).
  Reusing a credential under a new profile name would still share that secret.
* For GitHub, [generate a fine-grained token](https://github.com/settings/personal-access-tokens/new)
  for **gbdubs**, with only **offline-internet** selected and **Contents**
  set to **Read and write**. Use an expiration date and record it.
  [GitHub's release API](https://docs.github.com/en/rest/releases/releases#create-a-release)
  uses this permission. Paste the new token at the hidden prompt. Publication
  uses the API directly, independent of the Mac's Git credentials, `gh`
  login and environment tokens. The script checks the token type, not the
  repository selection. Verify that selection on GitHub.

### 4. Authorize the release tools once

On the deployment Mac, run this in your own Terminal after setup, after
replacing a credential, or if an older installation prompts on each signature.

```sh
scripts/release.py authorize
```

Expect several **one-time** prompts. Enter the Ark release keychain password
in the macOS unlock dialog. Approve the Ark helper's request to change the
signing key's access control. Apple's `security` tool may then prompt separately
in Terminal for each item needing a partition update. Never pass a password
on the command line. Repeating the command skips grants already in place.

The command requires the pinned Developer ID identity and just one private
key in this keychain. It authorizes `/usr/bin/codesign` for the signing key
and `/usr/bin/security` for the two Ark items listed above (update signing
and GitHub). It preserves existing trusted apps and partition IDs, and
leaves the notary profile alone. It never grants all applications access.
Other processes running as this user can invoke these tools while the keychain
is unlocked. Use a trusted deployment account.

Both `authorize` and `check` run two passes in a single unlock session.
Each signs a disposable executable and update manifest, checks the signatures,
reads notarization history and checks GitHub repository access. Neither creates
a tag, release or notarization submission. An actual upload is the first test
of write access.

After setup, verify in a fresh session with `scripts/release.py check`.
Expect only the initial unlock prompt across both passes. Success verifies
the operations, so also check the prompt count. A regular release checks
permissions without changing them and locks the keychain again on exit.
Sleep or the four-hour timeout can require an additional unlock.

Back up the locked Ark keychain and the Ark Release folder securely, separately
from the password. Test recovery before relying on them. The release command
never provisions keys. Restore the same update key on a replacement deployment
Mac. Changing the public key silently would strand installed copies. To replace
an expiring token, remove only Ark's GitHub item in Keychain Access and repeat
`github`. To replace the Apple profile, repeat `notary`. Rotate or revoke only
the corresponding Ark credential. Run `authorize` after replacing an item.

## Publish a version

The repository's visibility determines who can download its releases. A
private release works for manual downloads by authorized users. Installed
copies fetch `https://github.com/gbdubs/offline-internet/releases/latest/download`
without a token. Automatic app and catalog updates need public assets at that
address. Never embed a repository token in Ark. The release command does not
change repository visibility.

1. Merge the desired `VERSION` (for example `0.3.0`) and public key into
   `master`. Use a clean deployment checkout of the exact current
   `origin/master` commit. Review the source and run `sh scripts/check.sh`.
2. Run the following command only when ready to publish.

   ```sh
   scripts/release.py "$(cat VERSION)"
   ```

3. Unlock the Ark keychain when prompted. The command builds both Mac
   architectures in temporary staging, signs the nested code and app with
   hardened runtime and secure timestamps, notarizes and staples the app,
   then signs and notarizes its disk image. It unpacks and checks the update
   ZIP and validates the signature on the manifest. The keychain is locked
   again on exit.
4. The command rechecks GitHub's master commit and version, creates an
   annotated `vX.Y.Z` tag and uploads six files to a draft. It compares GitHub's
   SHA-256 digests with the local files and verifies the tag before making
   the release latest. The files stay under `dist/releases/vX.Y.Z/`.

If a run fails, check the tag, draft, local artifacts and any Apple submission
ID before retrying. For a pre-tag failure, move the failed output aside
after inspection. After tag creation, reconcile the exact commit and draft
before proceeding. Never overwrite a published version or replace its assets.
Ordinary builds use `scripts/build-app.sh` and never unlock the Ark keychain.
