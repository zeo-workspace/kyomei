#!/usr/bin/env bash
#
# Wraps the release's linux-amd64 archive into a .deb and an .rpm.
#
# It compiles nothing: the binaries are the ones build-release.sh put in the
# archive, so every format ships the same bytes. The units and the documents come
# from this checkout, which has to be the one the archive was built from.
#
# nfpm is taken from PATH, else from the zeo-portable image (zeo-patches,
# release/portable/Containerfile), which pins it by sha256. Either has to be
# NFPM_VERSION.
#
# Usage: ./scripts/build-packages.sh X.Y.Z [directory with the archive, default dist]

set -euo pipefail

readonly NFPM_VERSION="2.47.0"

die() {
	printf 'build-packages: %s\n' "$*" >&2
	exit 1
}

version="${1-}"
[[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 X.Y.Z [directory with the archive]"
for tool in go envsubst tar sha256sum; do
	command -v -- "${tool}" >/dev/null || die "required tool not found on PATH: ${tool}"
done

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
dist="$(cd -- "${2-${root}/dist}" && pwd -P)"
name="kyomei-${version}-linux-amd64"
deb="kyomei_${version}-1_amd64.deb"
rpm="kyomei-${version}-1.x86_64.rpm"

work="$(mktemp -d)"
trap 'rm -rf -- "${work}"' EXIT

nfpm=(nfpm)
if ! command -v nfpm >/dev/null; then
	command -v docker >/dev/null || die "neither nfpm ${NFPM_VERSION} nor docker is on PATH"
	image="$(docker images --format '{{.Repository}}:{{.Tag}}' zeo-portable)"
	image="${image%%$'\n'*}"
	[[ -n "${image}" ]] || die "nfpm ${NFPM_VERSION} is not on PATH and there is no zeo-portable image"
	nfpm=(docker run --rm --network none --user "$(id -u):$(id -g)" --env SOURCE_DATE_EPOCH
		--volume "${work}:${work}" --entrypoint nfpm "${image}")
fi
found="$("${nfpm[@]}" --version)"
[[ "${found}" =~ GitVersion:[[:space:]]+v?"${NFPM_VERSION}"([[:space:]]|$) ]] ||
	die "nfpm has to be ${NFPM_VERSION}"

# The files carry the release's own date, so the same archive gives the same packages.
heading="$(grep -m1 -F "## [${version}] — " "${root}/CHANGELOG.md")" ||
	die "CHANGELOG.md has no dated section for ${version}"
SOURCE_DATE_EPOCH="$(date -u -d "${heading##* }" +%s)"
export SOURCE_DATE_EPOCH

(cd -- "${dist}" && sha256sum --check --quiet "${name}.tar.gz.sha256") ||
	die "${name}.tar.gz does not match its .sha256"
tar -xzf "${dist}/${name}.tar.gz" -C "${work}"

stage="${work}/stage"
mkdir -p -- "${stage}/bin" "${stage}/units" "${stage}/doc" "${work}/out"
for binary in kyomei kyomeid; do
	install -m 0755 -- "${work}/${name}/${binary}" "${stage}/bin/${binary}"
	printed="$("${stage}/bin/${binary}" --version)"
	[[ "${printed}" == "${version}" ]] || die "${binary} prints ${printed}, not ${version}"
done
install -m 0644 -- "${root}"/contrib/systemd/*.{service,timer} "${stage}/units/"
install -m 0644 -- "${work}/${name}/README.md" "${work}/${name}/CHANGELOG.md" \
	"${root}/docs/TEAM-COORDINATOR-PROPOSAL.md" "${stage}/doc/"

# The binaries contain Go's runtime and the modules below, whose BSD licences ask
# for their text beside a binary. `copyright` is the name Debian looks for. Go's own
# text is kept in packaging/, since a distribution's Go may not install it.
{
	printf 'kyomei %s\nSource: https://github.com/zeo-workspace/kyomei\n\n' "${version}"
	cat -- "${work}/${name}/LICENSE"
	printf '\n==== The Go runtime and standard library ====\n\n'
	cat -- "${root}/packaging/LICENSE-go"
	go version -m "${stage}/bin/kyomei" "${stage}/bin/kyomeid" |
		awk '$1 == "dep" { print $2, $3 }' | sort -u >"${work}/modules"
	while read -r module at; do
		dir="$(cd -- "${root}" && go list -m -f '{{.Dir}}' "${module}@${at}")"
		[[ -n "${dir}" ]] || die "${module} ${at} is not in the module cache (go mod download)"
		licences=("${dir}"/LICENSE*)
		[[ -f "${licences[0]}" ]] || die "${module} ${at} has no LICENSE file"
		printf '\n==== %s %s ====\n\n' "${module}" "${at}"
		cat -- "${licences[@]}"
	done <"${work}/modules"
} >"${stage}/doc/copyright"
chmod 0644 -- "${stage}/doc/copyright"
find "${stage}" -type d -exec chmod 0755 {} +
find "${stage}" -exec touch --no-dereference --date="@${SOURCE_DATE_EPOCH}" {} +

# shellcheck disable=SC2016  # the names are for envsubst, not for this shell
KYOMEI_STAGE="${stage}" KYOMEI_VERSION="${version}" \
	envsubst '${KYOMEI_STAGE} ${KYOMEI_VERSION}' <"${root}/packaging/nfpm.yaml" >"${work}/nfpm.yaml"
for file in "${deb}" "${rpm}"; do
	"${nfpm[@]}" package --config "${work}/nfpm.yaml" --packager "${file##*.}" \
		--target "${work}/out/${file}" >&2
done

cd -- "${work}/out"
for file in "${deb}" "${rpm}"; do
	sha256sum "${file}" >"${file}.sha256"
	install -m 0644 -- "${file}" "${file}.sha256" "${dist}/"
	printf '%s\n' "${dist}/${file}"
done
