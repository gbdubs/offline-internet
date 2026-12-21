#!/usr/bin/env python3
"""Build a signed Ark release locally and publish the verified assets to GitHub."""
import argparse
import base64
import hashlib
import http.client
import json
import os
from pathlib import Path
import plistlib
import re
import shutil
import signal
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
import release_keys as keys
from release_keys import ROOT, output, run

REPO = "gbdubs/offline-internet"
VERSION = re.compile(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")


def sha256(path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def github(endpoint, method="GET", data=None, asset=None):
    # No git push, gh login, credential helper, or ambient token. Send the Ark
    # token only to these two fixed HTTPS hosts. Never follow redirects.
    token = output(*keys.read_item(keys.GITHUB))
    if not re.fullmatch("github_pat_[A-Za-z0-9_]+", token):
        raise ValueError("Missing Ark fine-grained GitHub token.")
    headers = {"Authorization": "Bearer " + token, "User-Agent": "Ark-release"}
    connection = http.client.HTTPSConnection(
        "uploads.github.com" if asset else "api.github.com", timeout=300)
    url = "/repos/" + REPO + endpoint
    try:
        if asset:
            headers["Content-Type"] = "application/octet-stream"
            headers["Content-Length"] = str(asset.stat().st_size)
            with asset.open("rb") as f:
                connection.request("POST", url + "?name=" + asset.name, f, headers)
        else:
            headers["Content-Type"] = "application/json"
            connection.request(method, url, json.dumps(data) if data else None, headers)
        response = connection.getresponse()
        if response.status not in (200, 201):
            raise ValueError(f"GitHub {endpoint}: HTTP {response.status} {response.reason}")
        return json.load(response)
    finally:
        connection.close()


def check_source(version):
    origin = output("git", "remote", "get-url", "origin").removesuffix(".git")
    if origin not in (f"https://github.com/{REPO}", f"git@github.com:{REPO}"):
        raise ValueError(f"Expected origin to be github.com/{REPO}.")
    if output("git", "status", "--porcelain", "--untracked-files=all"):
        raise ValueError("Use a clean checkout of master for a release.")
    if (ROOT / "VERSION").read_text().strip() != version:
        raise ValueError("Release version must match the committed VERSION.")
    if output("git", "tag", "--list", "v" + version):
        raise ValueError("That local tag already exists.")
    if output("git", "rev-parse", "HEAD") != output("git", "rev-parse", "origin/master"):
        raise ValueError("Check out the exact origin/master commit before releasing.")
    output("git", "ls-files", "--error-unmatch", "release/public-key.txt")
    return output("git", "rev-parse", "HEAD")


def check_remote(commit, version):
    if github("/git/ref/heads/master")["object"]["sha"] != commit:
        raise ValueError("GitHub master has changed. Fetch and check out its current commit.")
    tag = "v" + version
    if any(ref["ref"] == "refs/tags/" + tag for ref in github("/git/matching-refs/tags/" + tag)):
        raise ValueError(f"{tag} already exists.")
    page = 1
    while True:
        releases = github(f"/releases?per_page=100&page={page}")
        for release in releases:
            name = release["tag_name"]
            match = VERSION.fullmatch(name.removeprefix("v"))
            if name == tag or (match and not release["draft"] and
                               tuple(map(int, match.groups())) >= tuple(map(int, version.split(".")))):
                raise ValueError(f"Choose a new version newer than {name}.")
        if len(releases) < 100:
            return
        page += 1


def publish(commit, version, assets):
    tag = "v" + version
    title = "Ark " + version
    if any(a.stat().st_size >= 2**31 for a in assets):
        raise ValueError("Each GitHub release asset must be smaller than 2 GiB.")
    hashes = {a.name: "sha256:" + sha256(a) for a in assets}
    if check_source(version) != commit:
        raise ValueError("The checkout changed during packaging.")
    check_remote(commit, version)
    obj = github("/git/tags", "POST", {"tag": tag, "message": title, "object": commit, "type": "commit"})
    github("/git/refs", "POST", {"ref": "refs/tags/" + tag, "sha": obj["sha"]})
    draft = github("/releases", "POST", {"tag_name": tag, "target_commitish": commit,
                   "name": title, "draft": True, "generate_release_notes": True})
    endpoint = f"/releases/{draft['id']}"
    print("Uploading to draft", draft["html_url"], flush=True)
    for asset in assets:
        github(endpoint + "/assets", asset=asset)
    uploaded = github(endpoint)
    if (not uploaded["draft"] or uploaded["tag_name"] != tag or
            {a["name"]: a.get("digest") for a in uploaded["assets"]} != hashes or
            github("/git/ref/tags/" + tag)["object"]["sha"] != obj["sha"]):
        raise ValueError("Tag or uploaded SHA-256 mismatch. Inspect the draft before continuing.")
    print(github(endpoint, "PATCH", {"draft": False, "make_latest": "true"})["html_url"])


def sign(path, signer, image=False):
    args = [] if image else ["--options", "runtime"]
    run("/usr/bin/codesign", "--force", "--sign", signer, "--keychain", keys.KEYCHAIN,
        "--timestamp", *args, path)
    run("/usr/bin/codesign", "--verify", "--strict", path)
    # Same-team certificates can have identical names. Check what codesign
    # actually embedded against the certificate issued for Ark's CSR.
    with tempfile.TemporaryDirectory() as tmp:
        details = output("/usr/bin/codesign", "-dvvv", f"--extract-certificates={tmp}/cert",
                         path, stderr=subprocess.STDOUT)
        leaf = Path(tmp) / "cert0"
        if not leaf.is_file() or hashlib.sha1(leaf.read_bytes()).hexdigest().upper() != signer:
            raise ValueError(f"Signature on {path} does not use Ark's pinned certificate.")
    if ("Authority=Developer ID Application:" not in details or "Timestamp=" not in details or
            (not image and "runtime" not in details)):
        raise ValueError(f"Missing Developer ID, secure timestamp or hardened runtime on {path}")


def sign_app(app, signer):
    # Helpers in Resources are sealed as data. Sign them and nested bundles
    # inside out before sealing Ark. Never use --deep to sign a release.
    resources = app / "Contents/Resources"
    for folder in ("runtime", "tools"):
        for item in sorted((resources / folder).rglob("*"), key=lambda p: -len(p.parts)):
            if item.is_symlink():
                continue
            if item.is_dir() and item.suffix in (".app", ".framework", ".xpc", ".appex"):
                sign(item, signer)
            elif item.is_file() and "Mach-O" in output("/usr/bin/file", "-b", item):
                sign(item, signer)
    sign(resources / "ark-server", signer)
    sign(app, signer)
    run("/usr/bin/codesign", "--verify", "--strict", "--deep", app)


def notarize(archive, target):
    result = json.loads(output("xcrun", "notarytool", "submit", archive, *keys.NOTARY,
                               "--wait", "--output-format", "json"))
    if result.get("status") != "Accepted":
        raise ValueError(f"Apple did not accept submission {result.get('id')}: {result.get('status')}")
    run("xcrun", "stapler", "staple", target)
    run("xcrun", "stapler", "validate", target)


def manifest(server, app, out):
    # Stream the Go-format Ed25519 key straight from Keychain to Ark.
    with subprocess.Popen(keys.read_item(keys.UPDATE), stdout=subprocess.PIPE) as reader:
        run(server, "release", "--app", app, "--key", "/dev/stdin", "--out", out, stdin=reader.stdout)
        if reader.wait():
            raise ValueError("Could not read Ark's update key.")


def check_credentials(signer, tmp):
    proof = tmp / "proof"
    shutil.copyfile("/usr/bin/true", proof)
    sign(proof, signer)
    run("xcrun", "notarytool", "history", *keys.NOTARY, "--output-format", "json",
        stdout=subprocess.DEVNULL)
    repo = github("")
    if repo["full_name"] != REPO or not repo["permissions"]["push"]:
        raise ValueError("Ark's token needs write permission to the release repository.")
    if repo["private"]:
        print("Private repository. Installed apps cannot fetch GitHub updates anonymously.")


def package(app, server, signer, version, tmp, out):
    sign_app(app, signer)
    archive = tmp / "notarize.zip"
    run("ditto", "-c", "-k", "--keepParent", app, archive)
    notarize(archive, app)
    run("spctl", "--assess", "--type", "execute", app)
    manifest(server, app, out)
    # Verify the same archive and extraction path used by Care & Updates.
    zipfile = out / f"Ark-{version}.zip"
    unpacked = tmp / "unpacked"
    run("ditto", "-x", "-k", zipfile, unpacked)
    run("/usr/bin/codesign", "--verify", "--deep", "--strict", unpacked / "Ark.app")
    run("xcrun", "stapler", "validate", unpacked / "Ark.app")
    image = out / f"v{version}-Ark-macos-apple-silicon.dmg"
    run("hdiutil", "create", "-volname", f"Ark {version}", "-srcfolder", unpacked,
        "-format", "ULMO", image)
    sign(image, signer, image=True)
    notarize(image, image)
    run("hdiutil", "verify", image)
    checksum = out / (image.name + ".sha256")
    checksum.write_text(f"{sha256(image)}  {image.name}\n")
    return [image, checksum, zipfile, out / f"catalog-{version}.json",
            out / "ark-release.json", out / "ark-release.json.sig"]


def release(version):
    if not VERSION.fullmatch(version):
        raise ValueError("Use a release version like 0.3.0.")
    commit = check_source(version)
    if not keys.KEYCHAIN.is_file() or not keys.SIGNER.is_file():
        raise ValueError("Complete the deployment Mac setup in docs/releases.md before building.")
    out = ROOT / "dist/releases" / ("v" + version)
    if out.exists():
        raise ValueError(f"{out} exists. Inspect the previous attempt first.")
    out.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=out.parent) as directory:
        tmp = Path(directory)
        # Build and fetch dependencies while the signing keychain is locked.
        run("scripts/build-app.sh", "--release-stage", tmp, env=dict(os.environ, VERSION=version))
        app = tmp / "Ark.app"
        server = app / "Contents/Resources/ark-server"
        info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
        if (info["CFBundleVersion"] != version or info["CFBundleShortVersionString"] != version
                or output(server, "version") != version):
            raise ValueError("App and server versions must match the release.")
        for binary in (app / "Contents/MacOS/Ark", server):
            if set(output("lipo", "-archs", binary).split()) != {"arm64"}:
                raise ValueError(f"Expected an Apple Silicon binary at {binary}")
        if check_source(version) != commit:
            raise ValueError("The checkout changed during the build.")
        with keys.deployment_session() as signer:
            check_credentials(signer, tmp)
            check_remote(commit, version)
            out.mkdir()
            assets = package(app, server, signer, version, tmp, out)
            publish(commit, version, assets)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", metavar="init|certificate|notary|github|authorize|check|X.Y.Z")
    parser.add_argument("file", type=Path, nargs="?")
    args = parser.parse_args()
    if (args.action == "certificate") != bool(args.file):
        parser.error("Only certificate takes a file argument (.cer).")
    if args.file:
        args.file = args.file.resolve()
    os.chdir(ROOT)
    if args.action == "init":
        keys.initialize()
    elif args.action == "certificate":
        keys.certificate(args.file)
    elif args.action == "notary":
        keys.notary()
    elif args.action == "github":
        keys.github()
    else:
        if args.action not in ("authorize", "check") and not VERSION.fullmatch(args.action):
            parser.error("Use a setup command, check, or a version such as 0.3.0.")
        if not keys.PUBLIC.is_file():
            raise ValueError("Missing Ark update public key. See docs/releases.md for first-time setup.")
        pub = keys.PUBLIC.read_text().strip()
        if len(base64.b64decode(pub, validate=True)) != 32:
            raise ValueError("Invalid Ark update public key.")
        if args.action in ("authorize", "check"):
            with tempfile.TemporaryDirectory() as directory:
                tmp = Path(directory)
                server = tmp / "ark"
                run("go", "build", "-ldflags", "-X github.com/gbdubs/offline-internet/internal/update.PublicKey=" + pub,
                    "-o", server, "./cmd/ark")
                app = tmp / "Ark.app"
                app.mkdir()
                with keys.deployment_session(authorize=args.action == "authorize") as signer:
                    for attempt in (1, 2):
                        print(f"Credential check {attempt}/2", flush=True)
                        trial = tmp / str(attempt)
                        trial.mkdir()
                        manifest(server, app, trial / "release")
                        check_credentials(signer, trial)
                print("Credential checks passed. Nothing was published.")
        else:
            release(args.action)


if __name__ == "__main__":
    for sig in (signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, signal.default_int_handler)
    try:
        main()
    except (ValueError, OSError, subprocess.CalledProcessError, http.client.HTTPException) as error:
        sys.exit(str(error))
