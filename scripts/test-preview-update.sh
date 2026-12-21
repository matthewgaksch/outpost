#!/bin/sh
# Run from the panel repository on a disposable Docker host. The fixture
# redirects installer paths, ports and Compose names. It needs no sudo.
set -eu
d=${OUTPOST_TEST_DIR:?Set a private absolute fixture directory with install.sh}
case "$d" in /*) ;; *) exit 1 ;; esac
# upgrade retains the original unsigned-preview migration test. For previous,
# stage the last release's signed downloads separately and use its controller.
case "${1:-}" in
  fresh) ;;
  upgrade) test -s "$d/legacy.sh" ;;
  previous) test -s "$d/previous.sh"; test -s "${OUTPOST_TEST_PREVIOUS_DOWNLOADS:?Set the previous release downloads directory}/preview.txt" ;;
  *) echo "Use fresh, upgrade or previous" >&2; exit 1 ;;
esac
# The candidate is the version this checkout builds.
candidate=$(awk -F'"' '/Version = "/ {print $2; exit}' internal/config/config.go)
test -n "$candidate"
export OUTPOST_TEST_CANDIDATE="$candidate"
# Use the generated website installers, never the registry-mode templates.
downloads=${OUTPOST_TEST_DOWNLOADS:-../outpost-site/public/downloads}
check_release() {
  grep -Fxq 'DISTRIBUTION=cloudflare' "$1" &&
    grep -Fq 'https://outpost.gaksch.net/downloads' "$1" &&
    test -s "$2/preview.txt.sig" &&
    awk -v version="$3" 'NR == 1 { ok = ($1 == "outpost" && $2 == "preview" && $3 == version) } END { exit !ok }' "$2/preview.txt" ||
    { echo "Expected a generated website installer and staged $3 preview bundle" >&2; exit 1; }
}
check_release "$d/install.sh" "$downloads" "$candidate"
if [ "$1" = previous ]; then
  previous=$(awk 'NR == 1 { print $3 }' "$OUTPOST_TEST_PREVIOUS_DOWNLOADS/preview.txt")
  if [ "$previous" = "$candidate" ]; then echo "The previous release must differ from $candidate" >&2; exit 1; fi
  check_release "$d/previous.sh" "$OUTPOST_TEST_PREVIOUS_DOWNLOADS" "$previous"
fi
run=$(mktemp -d "$d/fixture.XXXXXX")
echo "$run"
export COMPOSE_PROJECT_NAME=outpostrcfixture
export OUTPOST_INSTALL_DIR=$run/home
unset OUTPOST_PORT OUTPOST_SFTP_PORT OUTPOST_IMAGE
test -z "$(docker ps -aq --filter label=com.docker.compose.project=outpostrcfixture)"
test -z "$(docker ps -aq --filter name=^/outpostrcfixture-panel$)"
mkdir "$run/public"
cp -R "$downloads" "$run/public/downloads"
if [ "$1" = previous ]; then
  mv "$run/public/downloads" "$run/candidate"
  cp -R "$OUTPOST_TEST_PREVIOUS_DOWNLOADS" "$run/public/downloads"
fi
python3 -m http.server 19674 --bind 127.0.0.1 --directory "$run/public" >"$run/http.log" 2>&1 &
http=$!
trap 'if test -f "$run/home/docker-compose.yml";then (cd "$run/home";docker compose down --timeout 8);fi;kill "$http"' EXIT
sleep 1
kill -0 "$http"
for template in legacy previous install;do
  if [ "$template" = legacy ] && [ "$1" != upgrade ]; then continue; fi
  if [ "$template" = previous ] && [ "$1" != previous ]; then continue; fi
  sed -e 's|https://outpost.gaksch.net/downloads|http://127.0.0.1:19674/downloads|g' -e "s|/usr/local/bin|$run/bin|g" -e 's/gaksch-outpost/outpostrcfixture-panel/g' -e 's/run_root chown 0:0/true/' -e 's/if \[ "$(id -u)" -eq 0 \]; then/if true; then/' -e 's/while \[ "$i" -lt 30 \]/while [ "$i" -lt 8 ]/' "$d/$template.sh" > "$run/$template.sh"
  grep -Fq "$run/bin/outpost-ctl" "$run/$template.sh"
  if grep -qE '/usr/local/bin|container_name: gaksch-outpost' "$run/$template.sh"; then exit 1; fi
done
cd "$run"
ctl="$run/bin/outpost-ctl"
db="$run/home/data/outpost.db"
query() {
 (cd home;docker compose stop outpost >/dev/null)
 sqlite3 "$db" "$1"
 (cd home;docker compose start outpost >/dev/null)
 for _ in 1 2 3 4 5;do if /usr/bin/curl -fsS http://127.0.0.1:19868/api/system/health >/dev/null 2>&1;then return;fi;sleep 1;done
 exit 1
}
if [ "$1" = previous ]; then
 sh previous.sh --port 19868 --sftp-port 19869 >log
 "$ctl" version | grep -F "$previous"
 query 'create table rc_fixture(value); insert into rc_fixture values(42);'
 echo keep >home/data/keep
 mv public/downloads previous
 mv candidate public/downloads
 "$ctl" update >>log
 "$ctl" version | grep -F "$candidate"
 test "$(query 'select value from rc_fixture;')" = 42
 test "$(cat home/data/keep)" = keep
 echo "PASS $previous to $candidate controller upgrade"
elif [ "$1" = upgrade ];then
 sh legacy.sh --port 19868 --sftp-port 19869 >log
 "$ctl" version | grep preview
 query 'create table rc_fixture(value); insert into rc_fixture values(42);'
 echo keep >home/data/keep
 sh install.sh >>log
 "$ctl" version | grep -F "$candidate"
 query 'update rc_fixture set value=43;'
 "$ctl" rollback --restore-db >>log
 "$ctl" version | grep preview
 test "$(query 'select value from rc_fixture;')" = 42
 echo "PASS explicit schema rollback"
 export PATH="$run/bin:$PATH"
 cat >bin/curl <<'WRAPPER'
#!/bin/sh
case "$*" in
  */api/system/health*)
   if /usr/bin/curl -fsS http://127.0.0.1:19868/api/system/health 2>/dev/null | grep -Fq "$OUTPOST_TEST_CANDIDATE";then
     docker compose stop outpost >/dev/null
     sqlite3 "$OUTPOST_INSTALL_DIR/data/outpost.db" 'update rc_fixture set value=99;'
     touch "$OUTPOST_INSTALL_DIR/forced"
     exit 1
   fi ;;
esac
exec /usr/bin/curl "$@"
WRAPPER
 chmod +x bin/curl
 printf '#!/bin/sh\nexit 1\n' >bin/wget;chmod +x bin/wget
 if "$ctl" update >>log 2>&1;then echo unexpected success;exit 1;fi
 test -f home/forced
 test "$(query 'select value from rc_fixture;')" = 42
 "$ctl" version | grep preview
 echo "PASS failed health and migration rollback"
 mv bin/curl bin/curl.test
 cat >bin/cp <<'FAILCP'
#!/bin/sh
case "$*" in *".pre-update."*) echo "simulated out of space" >&2;exit 1;; esac
exec /bin/cp "$@"
FAILCP
 chmod +x bin/cp
 if "$ctl" update >>log 2>&1; then exit 1;fi
 grep -q "Snapshot failed" log
 mv bin/cp bin/cp.test
 "$ctl" version | grep preview
 echo "PASS failed snapshot resumes previous panel"
 "$ctl" update >>log
 "$ctl" version | grep -F "$candidate"
else
 sh install.sh --port 19868 --sftp-port 19869 >log
 "$ctl" version | grep -F "$candidate"
 echo keep >home/data/keep
fi
sh install.sh >>log
grep -q '^OUTPOST_PORT=19868$' home/.env
grep -q '^OUTPOST_SFTP_PORT=19869$' home/.env
grep -Eq '^OUTPOST_SEQUENCE=[0-9]+$' home/.env
cp home/.env original.env
sed 's/^OUTPOST_SEQUENCE=.*/OUTPOST_SEQUENCE=9999999999/' original.env >home/.env
if "$ctl" update >bad 2>&1;then exit 1;fi
grep 'older signed' bad
cp original.env home/.env
printf x >>public/downloads/preview.txt
if "$ctl" update >bad 2>&1;then exit 1;fi
grep 'Invalid release signature' bad
"$ctl" version | grep -F "$candidate"
"$ctl" uninstall --keep-data
test -f "$db"
test "$(cat home/data/keep)" = keep
test ! -f "$ctl"
test -z "$(docker network ls -q --filter name=^outpostrcfixture_default$)"
echo PASS
