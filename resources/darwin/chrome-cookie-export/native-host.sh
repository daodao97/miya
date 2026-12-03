#!/bin/sh
exec "$(dirname "$0")/../../MacOS/Miya" -chrome-cookie-native "${1:-}"
