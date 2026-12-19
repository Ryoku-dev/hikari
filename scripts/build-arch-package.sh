#!/usr/bin/env bash
# Build the Arch package from packaging/PKGBUILD and copy it (plus its sha256
# sidecar) into the output directory. In CI this runs as root inside the
# archlinux:base-devel container: makepkg refuses to run as root, so it sets up
# an unprivileged builder and re-execs itself as that user. Locally, as a normal
# user, it just runs makepkg.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out="${1:-$root/dist}"

if [[ "$(id -u)" -eq 0 ]]; then
  pacman -Syu --noconfirm --needed base-devel sudo
  id builder >/dev/null 2>&1 || useradd -m builder
  printf 'builder ALL=(ALL) NOPASSWD: /usr/bin/pacman\n' \
    > /etc/sudoers.d/hikari-builder
  chmod 0440 /etc/sudoers.d/hikari-builder
  chown -R builder:builder "$root"
  install -d -o builder -g builder "$out"
  exec sudo -u builder -H bash "${BASH_SOURCE[0]}" "$out"
fi

command -v makepkg >/dev/null || { echo "makepkg not found" >&2; exit 1; }

# The package version must match the daemon version the release tag is cut
# from, or the asset name would not line up with the tag.
version="$(sed -n 's/^[[:space:]]*version = "\([^"]*\)".*/\1/p' \
  "$root/cmd/hikarid/main.go" | head -n1)"
pkgver="$(sed -n 's/^pkgver=//p' "$root/packaging/PKGBUILD")"
pkgrel="$(sed -n 's/^pkgrel=//p' "$root/packaging/PKGBUILD")"
[[ "$pkgver" == "$version" ]] || {
  echo "PKGBUILD pkgver=$pkgver != daemon version $version" >&2
  exit 1
}
name="hikari-$pkgver-$pkgrel-x86_64.pkg.tar.zst"

cd "$root/packaging"
built=""
while IFS= read -r candidate; do
  if [[ "$(basename "$candidate")" == "$name" ]]; then
    built="$candidate"
    break
  fi
done < <(makepkg --packagelist)
[[ -n "$built" ]] || { echo "makepkg will not produce $name" >&2; exit 1; }

makepkg --clean --cleanbuild --syncdeps --noconfirm --nocheck
[[ -f "$built" ]] || { echo "expected package not produced: $built" >&2; exit 1; }
mkdir -p "$out"
out="$(cd "$out" && pwd)"
cp -f "$built" "$out/$name"
( cd "$out" && sha256sum "$name" > "$name.sha256" )
printf 'built %s\n' "$out/$name"