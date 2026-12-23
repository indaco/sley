#!/bin/sh
# The hook of the tests. One shared file: macOS checks each new script at its
# first run, which is slow. Each test gives its commands in the file "body".
read input
# The sh of macOS goes on after a syntax error in a sourced file.
sh -n "$(dirname "$0")/body" || exit 1
. "$(dirname "$0")/body"
echo '{"success": true}'
