"""Provision and unlock Ark's release credentials on the deployment Mac."""
import contextlib
import fcntl
import getpass
import hashlib
import json
from pathlib import Path
import re
import secrets
import shlex
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
HOME = Path.home() / "Library"
KEYCHAIN = HOME / "Keychains/ark-release.keychain-db"
STATE = HOME / "Application Support/Ark Release"
CSR = STATE / "Ark.certSigningRequest"
PUBLIC = ROOT / "release/public-key.txt"
SIGNER = STATE / "developer-id.sha1"
SECURITY = "/usr/bin/security"
OPENSSL = "/usr/bin/openssl"
UPDATE = "software.ark.release.ed25519"
GITHUB = "software.ark.release.github"
NOTARY = ("--keychain-profile", "ark-release", "--keychain", KEYCHAIN)


def output(*args, **kwargs):
    return subprocess.check_output(args, text=True, **kwargs).strip()


def run(*args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def read_item(service):
    return [SECURITY, "find-generic-password", "-a", "ark", "-s", service, "-w", KEYCHAIN]


@contextlib.contextmanager
def session(create=False):
    if KEYCHAIN.is_symlink() or (KEYCHAIN.exists() and KEYCHAIN.stat().st_nlink != 1):
        raise ValueError("Ark needs its own keychain file.")
    if not create and not KEYCHAIN.is_file():
        raise ValueError("Ark release keychain missing. See docs/releases.md for deployment setup.")
    STATE.mkdir(mode=0o700, exist_ok=True)
    with (STATE / "lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError("Another Ark release operation is running.") from None
        if create and (KEYCHAIN.exists() or CSR.exists() or PUBLIC.exists() or SIGNER.exists()):
            raise ValueError("Ark release configuration already exists. Never regenerate a deployed key.")
        try:
            if create:
                print("Choose a unique Ark keychain password in the macOS dialog.", flush=True)
                run(SECURITY, "create-keychain", "-P", KEYCHAIN)
                run(SECURITY, "set-keychain-settings", "-l", "-u", "-t", "14400", KEYCHAIN)
            else:
                run(SECURITY, "lock-keychain", KEYCHAIN)
                print("Unlock the Ark release keychain in the macOS dialog.", flush=True)
                run(SECURITY, "unlock-keychain", "-u", KEYCHAIN)
            yield
        finally:
            if KEYCHAIN.exists():
                run(SECURITY, "lock-keychain", KEYCHAIN)
                # Creation adds a keychain to the global list. Leave Ark out of
                # it so even a same-name certificate can't affect other projects.
                if create:
                    paths = shlex.split(output(SECURITY, "list-keychains", "-d", "user"))
                    if str(KEYCHAIN) in paths:
                        paths.remove(str(KEYCHAIN))
                        run(SECURITY, "list-keychains", "-d", "user", "-s", *paths)


@contextlib.contextmanager
def helper(name):
    with tempfile.TemporaryDirectory() as tmp:
        tool = Path(tmp) / name
        run("/usr/bin/swiftc", "-suppress-warnings", ROOT / "scripts" / (name + ".swift"),
            "-o", tool)
        yield tool


def authorize_tools(tool):
    print("Approve access for /usr/bin/codesign on Ark’s signing key if macOS asks.", flush=True)
    edits = json.loads(output(tool, "authorize", KEYCHAIN))
    for edit in edits:
        name = edit["name"]
        if name in (UPDATE, GITHUB):
            command = ["set-generic-password-partition-list", "-a", "ark", "-s", name]
            required = "apple-tool:"
        elif name == "signing" and edit.get("label"):
            command = ["set-key-partition-list", "-s", "-t", "private", "-l", edit["label"]]
            required = "apple:"
        else:
            raise ValueError("Unexpected Ark keychain item.")
        partitions = edit["partitions"]
        if required not in partitions.split(","):
            raise ValueError("Missing required tool partition.")
        print(f"Enter the Ark keychain password in Terminal to authorize {name}.", flush=True)
        # Apple reads the password directly from the TTY. Never use -k.
        run(SECURITY, *command, "-S", partitions, KEYCHAIN, stdout=subprocess.DEVNULL)


@contextlib.contextmanager
def deployment_session(authorize=False):
    if authorize and not sys.stdin.isatty():
        raise ValueError("Run scripts/release.py authorize in your own Terminal.")
    with helper("release-access") as tool, session():
        signer = identity()
        if authorize:
            authorize_tools(tool)
        try:
            run(tool, "check", KEYCHAIN)
        except subprocess.CalledProcessError:
            raise ValueError("Check Ark's permissions with scripts/release.py authorize in Terminal.") from None
        yield signer


def initialize():
    with helper("store-release-key") as tool, session(create=True):
        # certtool generates the RSA key in this keychain with a default ACL.
        # RSA 2048, signing only, SHA-256, challenge, common name, five blanks.
        name = "Ark Developer ID Application"
        answers = f"{name}\nr\n2048\ny\ns\n2\ny\n{secrets.token_hex(12)}\n{name}\n\n\n\n\n\ny\n"
        run("/usr/bin/certtool", "r", CSR, f"k={KEYCHAIN}", "a",
            input=answers, text=True, stdout=subprocess.DEVNULL, timeout=30)
        run(OPENSSL, "req", "-in", CSR, "-verify", "-noout")
        PUBLIC.parent.mkdir(exist_ok=True)
        public = output(tool, KEYCHAIN, UPDATE)
        with PUBLIC.open("x") as pin:
            print(public, file=pin)
    print(f"Upload {CSR} for a new Developer ID Application certificate.\nCommit only {PUBLIC}.")


def identity():
    if not SIGNER.exists():
        raise ValueError("Install Ark's new Developer ID Application certificate first.")
    fingerprint = SIGNER.read_text().strip()
    identities = output(SECURITY, "find-identity", "-v", "-p", "codesigning", KEYCHAIN)
    if not re.fullmatch("[A-F0-9]{40}", fingerprint) or not re.search(
            rf'\b{fingerprint} "Developer ID Application: ', identities):
        raise ValueError("Ark's pinned Developer ID Application identity is missing or invalid.")
    return fingerprint


def certificate(path):
    # Apple's .cer is DER. Match the public key to Ark's own CSR before import.
    cert = (OPENSSL, "x509", "-inform", "der", "-in", path)
    if output(*cert, "-noout", "-pubkey") != output(OPENSSL, "req", "-in", CSR, "-noout", "-pubkey"):
        raise ValueError("This certificate was not issued for Ark's key.")
    if "CN=Developer ID Application:" not in output(*cert, "-noout", "-subject"):
        raise ValueError("Expected a Developer ID Application certificate.")
    fingerprint = hashlib.sha1(path.read_bytes()).hexdigest().upper()
    with session():
        run(SECURITY, "add-certificates", "-k", KEYCHAIN, path)
        SIGNER.write_text(fingerprint + "\n")
        identity()


def github():
    if not sys.stdin.isatty():
        raise ValueError("Run github in your own Terminal to enter a new Ark-only token.")
    token = getpass.getpass("Ark fine-grained GitHub token: ")
    if not re.fullmatch("github_pat_[A-Za-z0-9_]+", token):
        raise ValueError("Expected a fine-grained GitHub token restricted to Ark.")
    with helper("store-release-key") as tool, session():
        run(tool, KEYCHAIN, GITHUB, input=token.encode())


def notary():
    if not sys.stdin.isatty():
        raise ValueError("Run notary in your own Terminal with fresh Ark credentials.")
    with session():
        run("xcrun", "notarytool", "store-credentials", "ark-release", "--keychain", KEYCHAIN)
