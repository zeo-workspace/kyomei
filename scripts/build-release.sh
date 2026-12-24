#!/usr/bin/env bash
#
# Builds the release's linux-amd64 archive for x86-64-v1, every 64-bit x86 CPU,
# and refuses a binary that does not start on an emulated first-generation one.
#
# The level is written out because Go takes it from the toolchain otherwise: a
# distribution may build Go with a default of v4, and 0.9.0 and 0.10.1 went out
# like that, refusing to start on any CPU without AVX-512.
#
# Usage: ./scripts/build-release.sh X.Y.Z [output directory, default dist]

set -euo pipefail

readonly LEVEL="v1"
readonly CPU="Opteron_G1"

die() {
	printf 'build-release: %s\n' "$*" >&2
	exit 1
}

version="${1-}"
[[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 X.Y.Z [output directory]"
for tool in go qemu-x86_64 tar sha256sum; do
	command -v -- "${tool}" >/dev/null || die "required tool not found on PATH: ${tool}"
done

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
mkdir -p -- "${2-${root}/dist}"
out="$(cd -- "${2-${root}/dist}" && pwd -P)"
name="kyomei-${version}-linux-amd64"
[[ ! -e "${out}/${name}" ]] || die "${out}/${name} already exists"
mkdir -- "${out}/${name}"

cd -- "${root}"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64="${LEVEL}" GOFLAGS='' \
	go build -trimpath -ldflags "-X main.version=${version}" \
	-o "${out}/${name}/" ./cmd/kyomei ./cmd/kyomeid ./cmd/kyomei-hook

for binary in kyomei kyomeid kyomei-hook; do
	path="${out}/${name}/${binary}"
	info="$(go version -m "${path}")"
	[[ "${info}" == *"GOAMD64=${LEVEL}"* ]] || die "${binary} was not built for ${LEVEL}"
	printed="$(qemu-x86_64 -cpu "${CPU}" "${path}" --version)" ||
		die "${binary} does not start on an emulated ${CPU}"
	[[ "${printed}" == "${version}" ]] || die "${binary} prints ${printed}, not ${version}"
done

cp -- LICENSE README.md CHANGELOG.md "${out}/${name}/"
cd -- "${out}"
tar --sort=name --owner=root:0 --group=root:0 -czf "${name}.tar.gz" "${name}"
sha256sum "${name}.tar.gz" >"${name}.tar.gz.sha256"
printf '%s\n' "${out}/${name}.tar.gz"
