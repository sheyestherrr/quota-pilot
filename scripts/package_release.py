"""Build CLIProxyAPI plugin store release assets.

Usage:
  package_release.py zip <version> <target>
      Package dist/<target>/quota-pilot.<ext> as
      dist/release/quota-pilot_<version>_<target>.zip
  package_release.py checksums <version>
      Write dist/release/checksums.txt; requires the zips for every target
      except macOS, which CI builds only on request
  package_release.py check <version> [tag]
      Check that names, versions, and links agree; with a tag, also check that
      it can be released
  package_release.py notes <version>
      Print the release notes: the version's CHANGELOG.md section and the
      targets that are missing from dist/release

Zip entries use fixed timestamps and modes, so rebuilding on the same machine
produces identical archives.
"""

import hashlib
import json
import os
import re
import sys
import zipfile
from pathlib import Path

PLUGIN_ID = "quota-pilot"
EXTENSIONS = {
    "linux_amd64": "so",
    "linux_arm64": "so",
    "darwin_amd64": "dylib",
    "darwin_arm64": "dylib",
    "windows_amd64": "dll",
}
OPTIONAL = {"darwin_amd64", "darwin_arm64"}
RELEASE = Path("dist") / "release"
FIXED_TIME = (1980, 1, 1, 0, 0, 0)


def check_version(version):
    if not re.fullmatch(r"\d+(\.\d+)+", version):
        sys.exit(
            f"invalid version {version!r}; expected dotted numbers without a leading v"
        )


def add(archive, source, mode):
    entry = zipfile.ZipInfo(source.name, FIXED_TIME)
    entry.external_attr = (0o100000 | mode) << 16
    entry.compress_type = zipfile.ZIP_DEFLATED
    archive.writestr(entry, source.read_bytes())


def package(version, target):
    check_version(version)
    if target not in EXTENSIONS:
        sys.exit(
            f"unsupported target {target!r}; expected one of {', '.join(EXTENSIONS)}"
        )
    library = Path("dist") / target / f"{PLUGIN_ID}.{EXTENSIONS[target]}"
    RELEASE.mkdir(parents=True, exist_ok=True)
    path = RELEASE / f"{PLUGIN_ID}_{version}_{target}.zip"
    with zipfile.ZipFile(path, "w") as archive:
        add(archive, library, 0o755)
        add(archive, Path("LICENSE"), 0o644)
        add(archive, Path("THIRD_PARTY_NOTICES.md"), 0o644)
    print(path)


def archives(version):
    """Return the zip of every target that was built and the targets without one."""
    paths = {t: RELEASE / f"{PLUGIN_ID}_{version}_{t}.zip" for t in sorted(EXTENSIONS)}
    built = [path for path in paths.values() if path.is_file()]
    return built, [target for target, path in paths.items() if path not in built]


def checksums(version):
    check_version(version)
    built, missing = archives(version)
    if required := [target for target in missing if target not in OPTIONAL]:
        # A partial set would break plugin store installs on the missing platforms.
        sys.exit(f"missing release archives: {', '.join(required)}")
    lines = "".join(
        f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n"
        for path in built
    )
    (RELEASE / "checksums.txt").write_text(lines)
    print(lines, end="")


def changelog(version):
    text = Path("CHANGELOG.md").read_text()
    match = re.search(
        rf"^## {re.escape(version)} \(\d{{4}}-\d\d-\d\d\)\n(.*?)(?=^## |\Z)",
        text,
        re.MULTILINE | re.DOTALL,
    )
    return match[1].strip() if match else ""


def check(version, tag=None):
    check_version(version)
    (plugin,) = json.loads(Path("registry.json").read_text())["plugins"]
    runtime = Path("internal/plugin/runtime.go").read_text()
    config = Path("internal/config/config.go").read_text()
    web = json.loads(Path("web/package.json").read_text())
    problems = []
    if plugin["id"] != PLUGIN_ID:
        problems.append(f"registry.json: the plugin ID is not {PLUGIN_ID}")
    if f'PluginID = "{PLUGIN_ID}"' not in config:
        problems.append(f"internal/config/config.go: PluginID is not {PLUGIN_ID}")
    if f'GitHubRepository: "{plugin["repository"]}"' not in runtime:
        problems.append("registry.json and runtime.go name different repositories")
    if web["version"] != version:
        problems.append(f"web/package.json: the version is not {version}")
    if tag:
        repository = os.environ.get("GITHUB_REPOSITORY")
        if tag != f"v{version}":
            problems.append(f"tag {tag} does not match version {version}")
        if not changelog(version):
            problems.append(f"CHANGELOG.md: no section '## {version} (YYYY-MM-DD)'")
        if repository and plugin["repository"] != f"https://github.com/{repository}":
            problems.append(f"registry.json: the repository is not {repository}")
    if problems:
        sys.exit("\n".join(problems))
    print(f"PASS: {PLUGIN_ID} {tag or version}")


def notes(version):
    text = changelog(version)
    if not text:
        sys.exit(f"CHANGELOG.md: no section '## {version} (YYYY-MM-DD)'")
    _, missing = archives(version)
    if missing:
        (plugin,) = json.loads(Path("registry.json").read_text())["plugins"]
        link = f"{plugin['repository']}/blob/v{version}/README.en.md#macos"
        text += f"\n\n**Not included:** {', '.join(missing)}. [How to build them]({link})."
    print(text)


def main():
    args = sys.argv[1:]
    if len(args) == 3 and args[0] == "zip":
        package(args[1], args[2])
    elif len(args) == 2 and args[0] == "checksums":
        checksums(args[1])
    elif len(args) in (2, 3) and args[0] == "check":
        check(*args[1:])
    elif len(args) == 2 and args[0] == "notes":
        notes(args[1])
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main()
