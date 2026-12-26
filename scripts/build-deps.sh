#!/usr/bin/env bash
#
# Packs the Go modules kyomei is compiled from, for whoever builds a release with
# no network: the Gentoo package reads this file (go-module.eclass) instead of
# asking Go's module proxy.
#
# go checks each module against go.sum. The network is used only for a module that
# this machine's own cache does not hold.
#
# Usage: ./scripts/build-deps.sh X.Y.Z [output directory, default dist]

set -euo pipefail

die() {
	printf 'build-deps: %s\n' "$*" >&2
	exit 1
}

version="${1-}"
[[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 X.Y.Z [output directory]"
for tool in go sha256sum tar xz; do
	command -v -- "${tool}" >/dev/null || die "required tool not found on PATH: ${tool}"
done

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
mkdir -p -- "${2-${root}/dist}"
dist="$(cd -- "${2-${root}/dist}" && pwd -P)"
name="kyomei-${version}-deps.tar.xz"
[[ ! -e "${dist}/${name}" ]] || die "${dist}/${name} already exists"

# The files carry the release's own date, so the same go.sum gives the same archive.
heading="$(grep -m1 -F "## [${version}] — " "${root}/CHANGELOG.md")" ||
	die "CHANGELOG.md has no dated section for ${version}"

work="$(mktemp -d)"
trap 'rm -rf -- "${work}"' EXIT
cached="$(go env GOMODCACHE)/cache/download"
proxies="$(go env GOPROXY)"

cd -- "${root}"
export GOMODCACHE="${work}/go-mod" GOFLAGS="-modcacherw"
GOPROXY="file://${cached},${proxies}" go mod download
tar --sort=name --owner=root:0 --group=root:0 --mtime="${heading##* } 00:00Z" \
	-C "${work}" -cf - go-mod | xz -9 -T1 >"${work}/${name}"

# Built from the archive itself and with no proxy: what is missing here would be
# missing there. After packing, because a build leaves its own files in the cache.
mkdir -- "${work}/check"
tar -xJf "${work}/${name}" -C "${work}/check"
GOPROXY=off GOMODCACHE="${work}/check/go-mod" GOCACHE="${work}/build" go build -o "${work}/bin/" ./cmd/... ||
	die "the modules are not enough to build kyomei"

cd -- "${work}"
sha256sum "${name}" >"${name}.sha256"
for file in "${name}" "${name}.sha256"; do
	install -m 0644 -- "${file}" "${dist}/${file}"
done
printf '%s\n' "${dist}/${name}"
