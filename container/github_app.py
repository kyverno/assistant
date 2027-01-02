"""Host-side GitHub App sign-in for the maintainer launcher. Python 3 standard library only."""
import hashlib
from http.client import HTTPException
import json
import os
from pathlib import Path
import re
import sys
import tempfile
import time
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import build_opener, HTTPRedirectHandler, Request


class AuthError(Exception):
    """Safe to display. Never include API response bodies or credentials."""


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


HTTP = build_opener(NoRedirect)
TOKEN_URL = "https://github.com/login/oauth/access_token"
REQUIRED = {"contents": "read", "issues": "write", "pull_requests": "write"}
ALLOWED = {**REQUIRED, "metadata": "read", "checks": "read", "actions": "read", "statuses": "read",
           "security_events": "read", "vulnerability_alerts": "read", "secret_scanning_alerts": "read"}


def request(url, token=None, **form):
    headers = {"Accept": "application/json", "User-Agent": "kyverno-assistant"}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = urlencode(form).encode() if form else None
    try:
        with HTTP.open(Request(url, data=data, headers=headers), timeout=20) as response:
            result = json.load(response)
    except HTTPError as e:
        e.close()
        raise AuthError(f"GitHub returned HTTP {e.code}. Check the public repository and app installation.") from None
    if not isinstance(result, dict):
        raise AuthError("Unexpected GitHub response.")
    return result


def device_login(client_id):
    device = request("https://github.com/login/device/code", client_id=client_id, scope="offline_access")
    if device.get("error") or not re.fullmatch(r"[A-Z0-9]{4}-[A-Z0-9]{4}", device.get("user_code", "")):
        raise AuthError("Could not start GitHub App sign-in. Check the client ID and enable device flow.")
    interval = max(5, device["interval"])
    deadline = time.monotonic() + device["expires_in"]
    retrying = False
    print(f"Open https://github.com/login/device and enter {device['user_code']} to approve the app.", file=sys.stderr)
    while time.monotonic() + interval < deadline:
        time.sleep(interval)
        if time.monotonic() >= deadline:  # The machine may have slept through the code's lifetime.
            break
        # The installation selects the repositories. A repository_id would narrow the grant to just one.
        try:
            result = request(TOKEN_URL, client_id=client_id, device_code=device["device_code"],
                             grant_type="urn:ietf:params:oauth:grant-type:device_code")
        except (OSError, HTTPException):
            # One dropped poll should not discard a pending device approval.
            if retrying:
                raise
            retrying = True
            print("Could not reach GitHub. Retrying with the same device code...", file=sys.stderr)
            continue
        retrying = False
        error = result.get("error")
        if not error:
            return result
        if error == "slow_down":
            interval = max(interval + 5, result.get("interval", 0))
        elif error == "expired_token":
            break
        elif error != "authorization_pending":
            raise AuthError("GitHub App sign-in was denied or failed. Check the app and try again.")
    raise AuthError("The device code expired. Run the launcher again for a new code.")


def public_repo(info):
    return info.get("private") is False and info.get("visibility") == "public"


def verify_access(token, repo, repo_id):
    # A public GET /repos/... succeeds even outside the installation. Check the actual grant instead.
    result = request("https://api.github.com/user/installations", token)
    if result.get("total_count") != 1 or len(result["installations"]) != 1:
        raise AuthError("Expected one accessible GitHub App installation for this repository.")
    installation = result["installations"][0]
    if (installation["repository_selection"] != "selected" or installation.get("suspended_at")
            or installation["account"]["login"].lower() != repo.split("/")[0].lower()):
        raise AuthError("Install the app on the target owner with Only select repositories.")
    permissions = installation["permissions"]
    if not REQUIRED.items() <= permissions.items() <= ALLOWED.items():
        raise AuthError("The app needs Contents read and only Issues and Pull requests write. See docs/setup.md.")
    # Require the complete selection in one response. A partial list could hide a private repository.
    result = request(f"https://api.github.com/user/installations/{installation['id']}/repositories?per_page=30", token)
    repos = result["repositories"]
    if result.get("total_count") != len(repos) or not 1 <= len(repos) <= 30:
        raise AuthError("Select 1 to 30 repositories so the launcher can verify the full list.")
    owner = installation["account"]["login"].lower()
    for item in repos:
        if not public_repo(item) or item["full_name"].split("/")[0].lower() != owner:
            raise AuthError("Select only public repositories belonging to the target owner.")
    if not any(item["id"] == repo_id and item["full_name"].lower() == repo.lower() for item in repos):
        raise AuthError(f"Select {repo} in the GitHub App installation.")
    login = request("https://api.github.com/user", token)["login"]
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9-]{0,38}", login):
        raise AuthError("Could not verify the GitHub login.")
    return login, sorted(item["full_name"] for item in repos)


def save_refresh_token(cache, refresh):
    with tempfile.TemporaryDirectory(dir=cache.parent) as tmp:
        rotated = Path(tmp) / "refresh"
        rotated.touch(mode=0o600)
        rotated.write_text(refresh)
        rotated.replace(cache)


def authorize(client_id, repo, runtime, instance, reset):
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9.-]*", client_id) or runtime not in ("openshell", "docker"):
        raise AuthError("Invalid GitHub App client ID or runtime.")
    info = request("https://api.github.com/repos/" + repo)
    if (not public_repo(info) or info["full_name"].lower() != repo.lower()
            or type(info["id"]) is not int or info["id"] <= 0):
        raise AuthError("GitHub App sign-in requires a public repository.")
    repo_id = info["id"]
    # Keep a separate host-only grant per instance. Rotating it invalidates the previous access token.
    config = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config")
    directory = config / "assistant" / "github-app"
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    # Hash the key so user-supplied names never become paths or collide on case-insensitive filesystems.
    key = f"{client_id}:{repo_id}:{runtime}:{instance}"
    cache = directory / hashlib.sha256(key.encode()).hexdigest()
    grant = None
    if cache.exists() and not reset:
        grant = request(TOKEN_URL, client_id=client_id, grant_type="refresh_token", refresh_token=cache.read_text())
        if grant.get("error") == "bad_refresh_token":
            grant = None
        elif grant.get("error"):
            raise AuthError("GitHub App refresh failed. Try again or use --reset to sign in again.")
    rotating = grant is not None
    if not rotating:
        grant = device_login(client_id)
    access = grant.get("access_token", "")
    refresh = grant.get("refresh_token", "")
    lifetime = grant.get("expires_in")
    if (grant.get("token_type") != "bearer" or grant.get("scope") or type(lifetime) is not int or lifetime <= 0
            or not re.fullmatch(r"ghu_[A-Za-z0-9_.-]+", access) or not re.fullmatch(r"ghr_[A-Za-z0-9_.-]+", refresh)):
        raise AuthError("Expected an expiring GitHub App user token. Check the app settings.")
    expires_at = int(time.time()) + lifetime
    # GitHub already invalidated the previous refresh token. Keep its replacement even if
    # verification fails, but never cache a new device login until access is verified.
    if rotating:
        save_refresh_token(cache, refresh)
    login, repos = verify_access(access, repo, repo_id)
    if not rotating:
        save_refresh_token(cache, refresh)
    print("  Selected repositories: " + ", ".join(repos), file=sys.stderr)
    expiry = time.strftime("%Y-%m-%d %H:%M UTC", time.gmtime(expires_at))
    print(f"  GitHub App access expires at {expiry}. Relaunch with --no-attach to refresh.", file=sys.stderr)
    return repo_id, login, expires_at, access


if __name__ == "__main__":
    # Only the launcher reads stdout. The device instructions go to the terminal on stderr.
    if len(sys.argv) != 6 or sys.stdout.isatty():
        sys.exit("Use the launcher's --github-app CLIENT_ID option.")
    try:
        print(*authorize(*sys.argv[1:5], reset=sys.argv[5] == "1"))
    except AuthError as exc:
        sys.exit(str(exc))
    except (OSError, HTTPException, ValueError, TypeError, KeyError, AttributeError):
        sys.exit("Could not complete GitHub App sign-in. Check connectivity, the app and the local config directory.")
