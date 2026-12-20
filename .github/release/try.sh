#!/usr/bin/env bash
# try.sh tries the programs of a release, which are in the directory DIR, as
# somebody who has just installed them would:
#
#	.github/release/try.sh DIR
#
# It needs go in the PATH.
set -euo pipefail

bin=$(cd "$1" && pwd)
PATH=$bin:$PATH
work=$(mktemp -d)
cd "$work"

cat > hello.gty <<'EOF'
package main

import (
	"fmt"
	"os"
	"strconv"
)

enum Shape { Circle(r int), Empty }

func area(text string) (int, error) {
	s := if text == "" { Shape.Empty } else { Shape.Circle(strconv.Atoi(text)? "radius") }
	return match s { Shape.Circle(r) => { return 3 * r * r }, Shape.Empty => 0 }, nil
}

func main() { fmt.Println(area(os.Args[1])) }
EOF

check() { # check WANT GOT
	if [ "$1" != "$2" ]; then
		echo "got: $2"
		echo "want: $1"
		exit 1
	fi
}

goty version
check "12 <nil>" "$(goty run hello.gty 2)"
check '0 radius: strconv.Atoi: parsing "x": invalid syntax' "$(goty run hello.gty x)"
check hello.gty "$(goty fmt hello.gty)"
grep -q 'var s Shape = if' hello.gty

go mod init example.com/hello 2> /dev/null
goty vet ./...
goty build -o hello.exe .
check "0 <nil>" "$(./hello.exe "")"

# The language server starts, and gopls with it. It installs gopls the first time,
# so the answer takes a while.
touch lsp.out
message() { printf 'Content-Length: %d\r\n\r\n%s' "${#1}" "$1"; }
{
	message '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"processId":null,"rootUri":null,"capabilities":{}}}'
	for _ in $(seq 600); do
		if grep -q '"serverInfo"' lsp.out; then break; fi
		sleep 1
	done
	message '{"jsonrpc":"2.0","method":"initialized","params":{}}'
	message '{"jsonrpc":"2.0","id":2,"method":"shutdown"}'
	message '{"jsonrpc":"2.0","method":"exit"}'
} | goty-lsp > lsp.out
grep -q '"serverInfo"' lsp.out
echo "goty and goty-lsp work"
