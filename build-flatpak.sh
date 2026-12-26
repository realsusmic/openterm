#!/usr/bin/env bash
# Prepare dependencies online, then compile in Flatpak's offline SDK.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")" && pwd)"
cd "$ROOT"
for tool in flatpak flatpak-builder cargo go python3 tar; do
  command -v "$tool" >/dev/null || { echo "Missing build tool: $tool" >&2; exit 1; }
done
ARCH="$(flatpak --default-arch)"
case "$ARCH" in x86_64|aarch64) ;; *) echo "Unsupported Flatpak architecture: $ARCH" >&2; exit 1;; esac
VERSION="$(python3 -c 'import tomllib; print(tomllib.load(open("Cargo.toml", "rb"))["package"]["version"])')"
mkdir -p target
WORK="$(mktemp -d "$ROOT/target/flatpak-source.XXXXXXXX")"
# Private directory from mktemp, never the checkout or a caller-supplied path.
trap 'rm -rf -- "$WORK"' EXIT
mkdir -p "$WORK/source" releases
tar --exclude='./.git' --exclude='./target' --exclude='./dist' --exclude='./releases' \
    --exclude='./.flatpak-builder' --exclude='./fuzz/target' --exclude='./fuzz/artifacts' \
    --exclude='./fuzz/corpus' -cf - . | tar -xf - -C "$WORK/source"
mkdir -p "$WORK/source/.cargo"
cargo vendor --locked --versioned-dirs --manifest-path "$WORK/source/Cargo.toml" \
  "$WORK/source/vendor" > "$WORK/source/.cargo/config.toml"
# cargo vendor emits an absolute path; the SDK receives this at its source root.
python3 - "$WORK/source/.cargo/config.toml" "$WORK/source/vendor" <<'PY'
import pathlib, sys
path = pathlib.Path(sys.argv[1])
path.write_text(path.read_text().replace(sys.argv[2], "vendor"))
PY
(cd "$WORK/source/agent" && go mod vendor)
python3 - "$ROOT/packaging/flatpak/dev.susmic.openterm.json" "$WORK" <<'PY'
import json, pathlib, sys
manifest = json.loads(pathlib.Path(sys.argv[1]).read_text())
work = pathlib.Path(sys.argv[2])
manifest["modules"][-1]["sources"][0]["path"] = str(work / "source")
(work / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
PY
flatpak remote-add --user --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo
flatpak install --user -y flathub org.gnome.Platform//49 org.gnome.Sdk//49 \
  org.freedesktop.Sdk.Extension.rust-stable//25.08 org.freedesktop.Sdk.Extension.golang//25.08
flatpak-builder --user --force-clean --repo="$ROOT/target/flatpak-repo" \
  "$ROOT/target/flatpak-build" "$WORK/manifest.json"
flatpak build-bundle --runtime-repo=https://dl.flathub.org/repo/flathub.flatpakrepo \
  "$ROOT/target/flatpak-repo" "$ROOT/releases/openterm-v$VERSION-linux-$ARCH.flatpak" \
  dev.susmic.openterm
echo "Built releases/openterm-v$VERSION-linux-$ARCH.flatpak"
