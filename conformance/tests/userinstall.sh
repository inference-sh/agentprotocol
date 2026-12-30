#!/bin/sh
# Runs in a plain Ubuntu image as root: adds the few base tools a cloud
# computer has (curl, certificates), creates an ordinary user with no sudo,
# and runs userinstall as that user. The nightly's userinstall job.
set -eu
apt-get update -qq >/dev/null
DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl ca-certificates >/dev/null
useradd -m -s /bin/bash maku
if command -v sudo >/dev/null; then echo "sudo is installed; the check needs a machine without it" >&2; exit 1; fi
su - maku -c "userinstall --agent '$AGENT'"
