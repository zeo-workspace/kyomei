#!/usr/bin/env bash
#
# Checks a downloaded release against its signature, and refuses it on anything
# missing or changed (I-16). There is no flag that turns a refusal into a warning.
#
# It needs bash, openssl and sha256sum, and nothing from the network.
#
# The public key is the one in the checkout this script belongs to, and never one
# found beside the download: whoever can replace an archive can replace a key next
# to it. SECURITY.md says how to get the key by another road.
#
# stdout is the path of each file that was checked; a file it does not name was not.
#
# Usage: ./scripts/verify-release.sh DIRECTORY X.Y.Z

set -euo pipefail

die() {
	printf 'verify-release: REFUSED: %s\n' "$*" >&2
	exit 1
}

version="${2-}"
[[ "$#" -eq 2 && -d "$1" && "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
	die "usage: $0 DIRECTORY X.Y.Z"
for tool in openssl sha256sum; do
	command -v -- "${tool}" >/dev/null || die "required tool not found on PATH: ${tool}"
done

script_dir="${BASH_SOURCE[0]%/*}"
[[ "${script_dir}" != "${BASH_SOURCE[0]}" ]] || script_dir="."
key="$(cd -- "${script_dir}/.." && pwd -P)/packaging/release-key.pub"
dir="$(cd -- "$1" && pwd -P)"
manifest="kyomei-${version}-SHA256SUMS"
signature="${manifest}.sig"

[[ -f "${key}" ]] || die "there is no public key at ${key}, so nothing can be checked"
fingerprint="$(openssl pkey -pubin -in "${key}" -outform DER 2>/dev/null | sha256sum)" ||
	die "${key} is not a public key"
fingerprint="${fingerprint%% *}"

cd -- "${dir}"
[[ -f "${manifest}" ]] || die "${manifest} is missing from ${dir}"
[[ -f "${signature}" ]] || die "${signature} is missing from ${dir}"

# openssl's manual promises these two words and says nothing of the exit status, so
# both are asked for.
verdict="$(openssl dgst -sha256 -verify "${key}" -signature "${signature}" "${manifest}" 2>/dev/null)" ||
	verdict=""
[[ "${verdict}" == "Verified OK" ]] ||
	die "${signature} does not verify with the key ${fingerprint}:" \
		"the manifest or the signature was changed, or another key signed it"

# The names carry the version, which is what refuses an older release, signed for
# real, that was renamed to look like this one. No name has a '/', so none leaves
# the directory, and '/' can separate them in ${listed}.
entry='^([0-9a-f]{64})  (kyomei[-_]([0-9.]+)-[A-Za-z0-9._-]+)$'
listed="/"
checked=()
while IFS= read -r line || [[ -n "${line}" ]]; do
	[[ "${line}" =~ ${entry} && "${BASH_REMATCH[3]}" == "${version}" ]] ||
		die "${manifest} has a line that does not name a file of ${version}"
	want="${BASH_REMATCH[1]}"
	file="${BASH_REMATCH[2]}"
	listed+="${file}/"
	if [[ ! -e "${file}" ]]; then
		printf 'verify-release: not in the directory, so not checked: %s\n' "${file}" >&2
		continue
	fi
	got="$(sha256sum <"${file}")" || die "${file} could not be read"
	[[ "${got%% *}" == "${want}" ]] || die "${file} is not the file that was signed: its SHA-256 differs"
	checked+=("${dir}/${file}")
done <"${manifest}"
[[ "${listed}" != "/" ]] || die "${manifest} lists no file"
[[ "${#checked[@]}" -gt 0 ]] || die "none of the files ${manifest} lists is in ${dir}"

# A directory is an archive somebody unpacked here, not something downloaded.
this_version="[^0-9.]${version//./\\.}([^0-9]|\$)"
for file in kyomei*; do
	[[ "${file}" =~ ${this_version} && ! -d "${file}" ]] || continue
	[[ "${file}" != "${manifest}" && "${file}" != "${signature}" ]] || continue
	[[ "${listed}" == *"/${file}/"* ]] ||
		die "$(printf '%q' "${file}") is not in the signed manifest: nothing vouches for it"
done

printf 'verify-release: signed by the key %s\n' "${fingerprint}" >&2
printf '%s\n' "${checked[@]}"
