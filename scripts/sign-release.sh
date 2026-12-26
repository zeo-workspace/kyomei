#!/usr/bin/env bash
#
# Lists every artefact of a release in one manifest, kyomei-X.Y.Z-SHA256SUMS, and
# signs that manifest. verify-release.sh is the other half (I-16).
#
# KYOMEI_RELEASE_KEY names the private key file, which stays outside any repository.
# cosign asks for its passphrase, or reads it from COSIGN_PASSWORD; this script
# never sees it. docs/RELEASING.md says how the key pair is made and replaced.
#
# It signs with a key pair and never keyless: keyless writes the signer's identity
# to a public log. Nothing is uploaded, and nothing uses the network.
#
# The signature is plain ECDSA over SHA-256, which openssl checks without cosign.
#
# Usage: ./scripts/sign-release.sh X.Y.Z [directory with the artefacts, default dist]

set -euo pipefail

die() {
	printf 'sign-release: %s\n' "$*" >&2
	exit 1
}

version="${1-}"
[[ "${version}" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "usage: $0 X.Y.Z [directory with the artefacts]"
for tool in base64 cosign git openssl realpath sha256sum; do
	command -v -- "${tool}" >/dev/null || die "required tool not found on PATH: ${tool}"
done

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
dist="$(cd -- "${2-${root}/dist}" && pwd -P)"
manifest="kyomei-${version}-SHA256SUMS"
signature="${manifest}.sig"
# What the build-*.sh scripts make. Each has its .sha256 beside it.
artefacts=(
	"kyomei-${version}-linux-amd64.tar.gz"
	"kyomei_${version}-1_amd64.deb"
	"kyomei-${version}-1.x86_64.rpm"
	"kyomei-${version}-deps.tar.xz"
)

work="$(mktemp -d)"
trap 'rm -rf -- "${work}"' EXIT

# From the commit and not from the file, which may not be what users will get.
public="packaging/release-key.pub"
git -C "${root}" show "HEAD:./${public}" >"${work}/release-key.pub" ||
	die "${public} is not committed, so nobody could check a signature (docs/RELEASING.md)"

key="$(realpath --canonicalize-existing -- "${KYOMEI_RELEASE_KEY-}" 2>/dev/null)" && [[ -f "${key}" ]] ||
	die "KYOMEI_RELEASE_KEY has to name the private key file"
above="${key%/*}"
while [[ -n "${above}" ]]; do
	[[ ! -e "${above}/.git" ]] || die "the private key is inside a repository, ${above}: move it out"
	above="${above%/*}"
done

cd -- "${dist}"
[[ ! -e "${manifest}" && ! -e "${signature}" ]] ||
	die "${version} is signed already: delete ${manifest} and its .sig only if they were never published"
listed="/"
for file in "${artefacts[@]}"; do
	for name in "${file}" "${file}.sha256"; do
		[[ -f "${name}" ]] || die "${name} is missing from ${dist}"
		listed+="${name}/"
	done
	[[ "$(sha256sum -- "${file}")" == "$(<"${file}.sha256")" ]] || die "${file} does not match its .sha256"
	sha256sum -- "${file}" "${file}.sha256" >>"${work}/${manifest}"
done

# verify-release.sh refuses a file of this version that is not listed, and signing
# one that nobody expected here would vouch for it. Directories are build leftovers.
this_version="[^0-9.]${version//./\\.}([^0-9]|\$)"
for file in kyomei*; do
	[[ "${file}" =~ ${this_version} && ! -d "${file}" ]] || continue
	[[ "${listed}" == *"/${file}/"* ]] ||
		die "$(printf '%q' "${file}") is not an artefact this script knows: remove it, or add it to the list"
done

# cosign 3 publishes to Sigstore's public log unless a signing configuration names
# no service, and downloads Sigstore's trust root unless it is given one. These two
# are empty, which leaves it nowhere to connect to.
printf '{"mediaType":"%s","rekorTlogConfig":{},"tsaConfig":{}}\n' \
	"application/vnd.dev.sigstore.signingconfig.v0.2+json" >"${work}/no-services.json"
printf '{"mediaType":"%s"}\n' \
	"application/vnd.dev.sigstore.trustedroot+json;version=0.1" >"${work}/no-roots.json"
cosign sign-blob --key "${key}" --signing-config "${work}/no-services.json" \
	--trusted-root "${work}/no-roots.json" --bundle "${work}/bundle.json" \
	"${work}/${manifest}" >&2 || die "cosign did not sign, so nothing was written"

# The signature leaves cosign's own format here, and openssl reads it as it is.
[[ "$(<"${work}/bundle.json")" =~ \"signature\":[[:space:]]*\"([A-Za-z0-9+/=]+)\" ]] ||
	die "there is no signature in what cosign wrote"
base64 --decode <<<"${BASH_REMATCH[1]}" >"${work}/${signature}"
verdict="$(openssl dgst -sha256 -verify "${work}/release-key.pub" \
	-signature "${work}/${signature}" "${work}/${manifest}" 2>/dev/null)" || verdict=""
[[ "${verdict}" == "Verified OK" ]] ||
	die "KYOMEI_RELEASE_KEY is not the private half of the committed ${public}, so nothing was written"

for file in "${manifest}" "${signature}"; do
	install -m 0644 -- "${work}/${file}" "${dist}/${file}"
	printf '%s\n' "${dist}/${file}"
done
