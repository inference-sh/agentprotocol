#!/bin/sh
# Runs in a plain Ubuntu image as root: adds the few base tools a cloud
# computer has (curl, certificates), with PREP=runtimes also node 24,
# bun, python's pip and unzip, creates an ordinary user with no sudo, and runs the checks
# as that user. The nightly's userinstall and userlogin jobs.
#
#   AGENTS="claude codex" TRACKS="tested newest" LOGIN=1 OUT=/out sh userinstall.sh
#
# Results go to $OUT (install-<agent>-<track>.json, login-<agent>-<track>.json).
# The exit status is 1 when a check on the tested version failed or changed:
# people are affected now. On the newest release it is a warning before the
# tested version is raised, and the exit status stays 0.
set -eu
apt-get update -qq >/dev/null
DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl ca-certificates >/dev/null
if [ "${PREP:-}" = runtimes ]; then
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq python3-pip xz-utils unzip >/dev/null
  arch=$(uname -m); case "$arch" in x86_64) arch=x64;; aarch64) arch=arm64;; esac
  curl -fsSL "https://nodejs.org/dist/v24.24.0/node-v24.24.0-linux-$arch.tar.xz" | tar -xJ -C /usr/local --strip-components=1
  curl -fsSL https://bun.sh/install | BUN_INSTALL=/usr/local bash >/dev/null
fi
useradd -m -s /bin/bash maku
if command -v sudo >/dev/null; then echo "sudo is installed; the check needs a machine without it" >&2; exit 1; fi
mkdir -p "$OUT" && chmod 777 "$OUT"
status=0
fail() { # fail <track> <message>
  if [ "$1" = tested ]; then echo "::error::$2"; status=1; else echo "::warning::$2 (a warning before the tested version is raised)"; fi
}
for agent in $AGENTS; do
  for track in ${TRACKS:-tested}; do
    flag=""; [ "$track" = newest ] && flag=--newest
    echo "===== install $agent ($track)"
    if ! su - maku -c "IMAGE='${IMAGE:-}' userinstall --agent '$agent' $flag --json '$OUT/install-$agent-$track.json'"; then
      fail "$track" "install $agent failed on the $track version"
    fi
    if [ -n "${LOGIN:-}" ]; then
      echo "===== sign-in $agent ($track)"
      if ! su - maku -c "PATH=\$HOME/.local/bin:\$PATH userlogin --agent '$agent' --probe --track '$track' --json '$OUT/login-$agent-$track.json'"; then
        fail "$track" "sign-in for $agent changed on the $track version"
      fi
    fi
  done
done
exit $status
