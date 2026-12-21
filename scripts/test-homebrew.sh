#!/bin/bash
# Run in a disposable Homebrew prefix and Docker engine. Supply two local
# "docker save | gzip" archives tagged outpost-cloudflare:aabbbcc0{1,2}-ARCH.
set -euo pipefail
prefix=${OUTPOST_TEST_BREW:?Set the isolated Homebrew prefix}
images=${1:?Provide the directory containing both test archives}
d=$(mktemp -d "$HOME/outpost-brew-test.XXXXXXXX")
export PATH="$prefix/bin:$PATH" XDG_CONFIG_HOME="$d/config" HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_ANALYTICS=1 HOMEBREW_CACHE="$d/cache"
[[ $(brew --prefix) == "$prefix" && "$prefix" != /opt/homebrew && "$prefix" != /usr/local ]]
tap="$prefix/Library/Taps/optest/homebrew-local"
root=$d/data-test
ctl="$prefix/bin/outpost-ctl"
[[ ! -e "$ctl" && ! -L "$ctl" && ! -e "$prefix/Caskroom/outpost" && ! -e "$tap" ]]
[[ -z $(docker ps -aq --filter name=opbrewfixture) ]]
arch=$(docker version --format '{{.Server.Arch}}')
echo "Testing in $d"
mkdir -p "$d/scripts" "$tap/Casks"
cp scripts/{install,uninstall}.sh scripts/package-homebrew.py "$d/scripts"
sed "s|\$HOME/.local/share/gaksch-outpost|$root|g" scripts/homebrew.sh > "$d/scripts/homebrew.sh"
grep -Fqx "root=\"$root\"" "$d/scripts/homebrew.sh"
for f in "$d"/scripts/*.sh; do
  sed 's/gaksch-outpost/opbrewfixture/g' "$f" >"$f.new"
  mv "$f.new" "$f"
done
for v in 1 2; do
  tag="aabbbcc0$v"
  [[ -z $(docker image ls -q "outpost-cloudflare:$tag-$arch") ]]
  : > "$d/images"
  for cpu in amd64 arm64; do
    file=$d/outpost-$tag-$cpu.tar.gz
    if [[ "$cpu" == "$arch" ]]; then cp "$images/outpost-$tag-$cpu.tar.gz" "$file"
    else echo unused > "$file"; fi
    echo "$cpu $tag $(openssl dgst -sha256 "$file" |awk '{print $NF}')" >> "$d/images"
  done
  python3 "$d/scripts/package-homebrew.py" "$d/images" "$d/v$v" --version "1.0.0-rc.$((v + 2))"
  sed "s|https://outpost.gaksch.net/downloads|file://$d/v$v|" "$d/v$v/outpost.rb" > "$d/$v.rb"
done
git init -q "$tap"
cp "$d/1.rb" "$tap/Casks/outpost.rb"
brew trust --cask optest/local/outpost
web=28681
sftp=28682
if [[ $(uname) == Linux ]]; then web=28781; sftp=28782; fi
HOMEBREW_OUTPOST_PORT=$web HOMEBREW_OUTPOST_SFTP_PORT=$sftp brew install optest/local/outpost
"$ctl" status
# Use a real disposable account to detect a fresh or damaged SQLite database.
export OUTPOST_TEST_PASSWORD
OUTPOST_TEST_PASSWORD=$(openssl rand -hex 20)
verify_account() {
  python3 - "$web" "$1" <<'PYTHON'
import json
import os
import sys
import urllib.request

base = f"http://127.0.0.1:{int(sys.argv[1])}/api/auth/"
password = os.environ["OUTPOST_TEST_PASSWORD"]
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def post(path, **body):
    request = urllib.request.Request(base + path, json.dumps(body).encode(),
                                     {"Content-Type": "application/json"})
    with opener.open(request, timeout=15) as response:
        return json.load(response)


if sys.argv[2] == "create":
    post("setup", username="fixture", email="fixture@example.test", password=password)
assert post("login", login="fixture", password=password)["token"]
print("PASS disposable administrator login")
PYTHON
}
verify_account create
docker exec opbrewfixture sh -ec 'mkdir -p /data/servers/testworld; echo keep >/data/servers/testworld/world; sha256sum /data/jwt.secret /data/servers/testworld/world' > "$d/check"
game=$(docker run -d --init --network none --label outpost.managed=true --name opbrewfixture-game --mount "type=bind,src=$root/data/servers/testworld,dst=/data" --entrypoint sleep "outpost-cloudflare:aabbbcc01-$arch" 3600)
docker inspect -f '{{.State.StartedAt}}' "$game" > "$d/start"
check_state() {
  verify_account login
  docker exec -i opbrewfixture sha256sum -c - < "$d/check"
  docker inspect -f '{{.State.StartedAt}}' "$game" | cmp "$d/start" -
  grep -qx "OUTPOST_PORT=$web" "$root/.env"
  grep -qx "OUTPOST_SFTP_PORT=$sftp" "$root/.env"
  grep -qx "OUTPOST_IMAGE=outpost-cloudflare:aabbbcc02-$arch" "$root/.env"
}
# Force the new package to fail after startup. Homebrew should restore
# the old cask, previous database and panel before the real upgrade.
sed -e 's/^  n=0$/  if grep -q aabbbcc02 .env; then return 1; fi; n=0/' "$d/scripts/homebrew.sh" > "$d/broken"
mv "$d/broken" "$d/scripts/homebrew.sh"
python3 "$d/scripts/package-homebrew.py" "$d/images" "$d/bad" --version 1.0.0-rc.3.1
sed "s|https://outpost.gaksch.net/downloads|file://$d/bad|" "$d/bad/outpost.rb" > "$tap/Casks/outpost.rb"
if brew upgrade outpost; then echo "Expected health check failure"; exit 1; fi
"$ctl" status
verify_account login
docker exec -i opbrewfixture sha256sum -c - < "$d/check"
grep -qx "OUTPOST_IMAGE=outpost-cloudflare:aabbbcc01-$arch" "$root/.env"
cp "$d/2.rb" "$tap/Casks/outpost.rb"
brew upgrade outpost
"$ctl" version
check_state
mv "$root/.engine" "$d/original"
echo wrong > "$root/.engine"
if "$ctl" remove-panel; then exit 1; fi
mv "$d/original" "$root/.engine"
check_state
brew uninstall outpost
test ! -e "$ctl"
test -z "$(docker ps -aq --filter 'name=^/opbrewfixture$')"
test -s "$root/.env"
brew trust --cask optest/local/outpost
brew install outpost
check_state
"$ctl" uninstall --remove-all --yes
test ! -d "$root/data"
test -z "$(docker ps -aq --filter name=opbrewfixture)"
brew uninstall outpost
test ! -e "$ctl"
echo "Homebrew lifecycle passed in $d"
