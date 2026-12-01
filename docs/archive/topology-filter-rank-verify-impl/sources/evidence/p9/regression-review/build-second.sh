#!/usr/bin/env bash
source "$(dirname "$0")/lib.sh"
for tree in p9a2 p9c2 p9b2; do build $tree; done
