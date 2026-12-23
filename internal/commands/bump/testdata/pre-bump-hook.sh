#!/bin/sh
# The hook of the tests. One shared file: macOS checks each new script at its
# first run, which is slow. Each test gives its commands in the file "body".
read input
. "$(dirname "$0")/body"
echo '{"success": true}'
