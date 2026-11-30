# Releasing

Releases are cut by pushing a `v*` tag. The `release` workflow runs the tests and publishes release archives for macOS, Linux and Windows with GoReleaser, using only the built-in `GITHUB_TOKEN` (no secrets to maintain). Release notes come from the commits since the previous tag; `docs:`, `test:`, `ci:` and `chore:` commits are left out.

The Homebrew formula lives in [Matthew-Eucaristo/homebrew-tap](https://github.com/Matthew-Eucaristo/homebrew-tap) as `Formula/decruft.rb` and is bumped by hand, which takes a minute and needs no token.

## One-time setup

- Enable **Settings → Code security → Private vulnerability reporting** (referenced by SECURITY.md).

## Each release

If the TUI changed visibly, re-record `demo/demo.gif` first (`vhs demo/demo.tape`, then check the frames) and commit it.

```sh
V=0.1.0
git tag v$V && git push origin v$V
SHA=$(curl -sL https://github.com/Matthew-Eucaristo/decruft/archive/refs/tags/v$V.tar.gz | shasum -a 256 | cut -d' ' -f1)
```

In a clone of the tap, create or update `Formula/decruft.rb` from `packaging/homebrew/decruft.rb` with the new version in `url` and `$SHA` in `sha256`, add a row to the tap README, commit `decruft $V`, and push. Then check it:

```sh
brew update
brew upgrade matthew-eucaristo/tap/decruft || brew install matthew-eucaristo/tap/decruft
brew test decruft
brew audit --strict --online matthew-eucaristo/tap/decruft
```

The formula `depends_on` fell, rustkill, nodekill and flutterkill from the same tap, so those formulae must exist there first. Release rustkill (and add it to the tap) before the decruft release that depends on it, or `brew install decruft` fails. Release flutterkill 0.3 (the first with the contract) before decruft, so a fresh install delegates Flutter items instead of only showing them.

## Arch Linux (AUR)

`packaging/aur/PKGBUILD` is the AUR package; CI's `arch` job builds, tests and installs it with makepkg on Arch. Per release, set `pkgver`, reset `pkgrel=1` and set `sha256sums` to `$SHA` from above, merge, then publish it from a clone of the AUR repository (an AUR account with your SSH key is needed once). Publish fell, rustkill, nodekill and flutterkill there first: decruft depends on them.

```sh
git clone ssh://aur@aur.archlinux.org/decruft.git aur-decruft
cp packaging/aur/PKGBUILD aur-decruft/ && cd aur-decruft
makepkg --printsrcinfo > .SRCINFO
git add PKGBUILD .SRCINFO && git commit -m "decruft $V" && git push
```
