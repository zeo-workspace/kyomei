# Signing a release

A release is signed so that a person who downloads it can tell it from a file somebody swapped
(invariant [I-16](overview/05-invariants.md)). One signature covers one manifest,
`kyomei-X.Y.Z-SHA256SUMS`, which lists every file of the release. The checking side is in
[`SECURITY.md`](../SECURITY.md#checking-a-download).

It is a key pair and not cosign's keyless mode, which writes the signer's identity to a public log.
Nothing is uploaded, and signing works with the network off.

## Once: make the key pair

Outside any repository, with a passphrase that is not used anywhere else. cosign asks for it twice.

```sh
install -d -m 0700 ~/.local/share/kyomei-release-key
cd ~/.local/share/kyomei-release-key
cosign generate-key-pair --output-key-prefix kyomei-release
```

`kyomei-release.key` is the private half, encrypted with the passphrase. Keep a copy of it on a disk that
is not this machine, and the passphrase in a password manager. From the checkout, commit the public half:

```sh
cp ~/.local/share/kyomei-release-key/kyomei-release.pub packaging/release-key.pub
git add packaging/release-key.pub
git commit -m "build: the public key releases are signed with"
openssl pkey -pubin -in packaging/release-key.pub -outform DER | sha256sum    # its fingerprint
```

**Publish the fingerprint somewhere that is not this GitHub repository**, such as the project's site or the
distribution package. Somebody who takes the repository over can replace the release and the key together;
the fingerprint elsewhere is what shows it.

Until `packaging/release-key.pub` is committed, both scripts refuse.

## Every release

```sh
./scripts/build-release.sh X.Y.Z
./scripts/build-packages.sh X.Y.Z
./scripts/build-deps.sh X.Y.Z
KYOMEI_RELEASE_KEY=~/.local/share/kyomei-release-key/kyomei-release.key ./scripts/sign-release.sh X.Y.Z
./scripts/verify-release.sh dist X.Y.Z
```

cosign asks for the passphrase. It also reads `COSIGN_PASSWORD`, for a run with nobody at the keyboard; an
exported variable outlives the command, so prefer the prompt.

Upload every file the last command prints, plus `kyomei-X.Y.Z-SHA256SUMS` and its `.sig`. A file added to a
published release later is refused by `verify-release.sh`, because the manifest does not list it: build
everything first, then sign.

A new kind of artefact goes in the `artefacts` list of `sign-release.sh`, which refuses a file it does not know.

## Replacing the key

1. Make a new pair, as above, in a new directory. Do not commit its public half yet.
2. Write the new fingerprint in the changelog of one more release, signed with the **old** key. The
   changelog is inside the signed archive, so whoever trusted the old key can trust the new one.
3. Commit the new `packaging/release-key.pub` and publish its fingerprint. The next release uses it.

An old release still checks with the key of its own time: run `verify-release.sh` from a checkout of its tag.

## If the key is lost, or leaks

- **Lost, or its passphrase forgotten:** nothing recovers it. Published releases still verify, but no new one
  can be signed with it, and step 2 above is not possible. Make a new pair, and announce the fingerprint
  wherever the old one was published.
- **Leaked, passphrase included:** whoever has it can sign anything as kyomei, and a signature cannot be
  revoked. Replace the key at once, without step 2, which the thief could imitate. Say publicly which
  versions are genuine, with their SHA-256.
