#!/usr/bin/env bash
# build.sh builds the programs of a release for each system, from the commit that
# is checked out, with the version in editors/vscode/package.json:
#
#	.github/release/build.sh DIR
#
# It leaves in DIR an archive for each system, with goty, goty-lsp and the
# licenses.
set -euo pipefail

mkdir -p "$1"
dist=$(cd "$1" && pwd)
cd "$(dirname "$0")/../.."
version=$(sed -n 's/^\t"version": "\(.*\)",$/\1/p' editors/vscode/package.json)
[ -n "$version" ]

work=$(mktemp -d)
trap 'rm -r "$work"' EXIT
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
	os=${target%/*} arch=${target#*/}
	dir=$work/$os-$arch
	mkdir "$dir"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -o "$dir/" ./cmd/goty ./cmd/goty-lsp
	cp LICENSE "$dir/LICENSE"
	cp internal/syntax/LICENSE "$dir/LICENSE-go" # of what goty has from Go
	name=goty_${version}_${os}_${arch}
	if [ "$os" = windows ]; then
		(cd "$dir" && zip -q -X "$dist/$name.zip" ./*)
	else
		tar -C "$dir" -czf "$dist/$name.tar.gz" --owner=0 --group=0 LICENSE LICENSE-go goty goty-lsp
	fi
	echo "$name"
done
