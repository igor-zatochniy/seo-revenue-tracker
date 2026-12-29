#!/usr/bin/env bash
# Builds the program for Windows with its PostgreSQL: an installer and a zip.
# Works on Linux and needs Go, curl, zip, unzip, NSIS 3, and windres from mingw-w64:
#   sudo apt-get install nsis binutils-mingw-w64-x86-64 zip unzip
# The version comes from version.txt, or from the first argument.
set -euo pipefail

# The same files as in SEO Auditor, checked by their sums.
postgres_url=https://registry.npmjs.org/@embedded-postgres/windows-x64/-/windows-x64-16.16.0-beta.19.tgz
postgres_sha256=77dd8768251d210428309a57c5619be138fbb9c8b59f8ba2358e9e13394fd94a
# Microsoft Visual C++ libraries: PostgreSQL does not start on a clean Windows without them.
runtime_url=https://files.pythonhosted.org/packages/c2/6e/7ba5696e9d8c1bcb01352f06e441497c308e84f75aba598400646ab31ca7/msvc_runtime-14.51.36231-cp313-cp313-win_amd64.whl
runtime_sha256=f3c3ac4f733a774f6ae209567e533bfde6f72dc1c10977733bfe09ce01e5b624

here=$(cd "$(dirname "$0")" && pwd)
version=${1:-$(cat "$here/version.txt")}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "A version looks like 1.0.0, not $version" >&2; exit 1; }
cd "$here/../.."
output=$PWD/dist
program="$output/SEO Revenue Tracker"
rm -rf "$output"
mkdir -p "$program/licenses/go"
work=$(mktemp -d)
trap 'rm -rf "$work" cmd/tracker/resource_windows_amd64.syso' EXIT

# download URL SHA256 FILE takes only the very file that the build was tested with.
download() {
  curl -fsSL --retry 3 "$1" -o "$3"
  echo "$2  $3" | sha256sum -c --quiet -
}

echo "SEO Revenue Tracker $version"
sed -e "s/@VERSION@/$version/g" -e "s/@VERSION_NUMBERS@/${version//./,},0/g" "$here/app.rc" > "$work/app.rc"
(cd "$here" && x86_64-w64-mingw32-windres --preprocessor=cat --codepage=65001 -O coff -F pe-x86-64 -i "$work/app.rc" -o "$work/app.syso")
cp "$work/app.syso" cmd/tracker/resource_windows_amd64.syso
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$version -X main.look=window" -o "$program/SEO Revenue Tracker.exe" ./cmd/tracker

echo "Database"
download "$postgres_url" "$postgres_sha256" "$work/postgres.tgz"
download "$runtime_url" "$runtime_sha256" "$work/runtime.zip"
mkdir "$work/postgres"
tar -xzf "$work/postgres.tgz" -C "$work/postgres"
unzip -q -j "$work/runtime.zip" '*/data/Scripts/*' -d "$work/runtime"
native=$work/postgres/package/native
pgsql=$program/pgsql
mkdir -p "$pgsql/bin" "$pgsql/lib" "$pgsql/share/extension"
cp "$native"/bin/{initdb,pg_ctl,postgres}.exe "$pgsql/bin/"
cp "$native"/bin/{icudt67,icuin67,icuio67,icutu67,icuuc67,libcrypto-3-x64,libiconv-2,libintl-9,liblz4,libpq,libssl-3-x64,libxml2,libxslt,libzstd,zlib1}.dll "$pgsql/bin/"
cp "$work"/runtime/{msvcp140,vcruntime140,vcruntime140_1}.dll "$pgsql/bin/"
# Extensions, samples, and translations of PostgreSQL stay out: nothing here uses them.
cp "$native"/lib/{dict_snowball,plpgsql,cyrillic_and_mic,euc2004_sjis2004,latin2_and_win1250,latin_and_mic}.dll "$native"/lib/{euc_,utf8_and_}*.dll "$pgsql/lib/"
cp "$native"/share/*.{bki,sql,txt,sample} "$pgsql/share/"
cp -R "$native"/share/{timezone,timezonesets,tsearch_data} "$pgsql/share/"
cp "$native"/share/extension/plpgsql* "$pgsql/share/extension/"

echo "Licenses"
cp LICENSE "$program/licenses/SEO Revenue Tracker.txt"
cp "$here"/licenses/* "$program/licenses/"
cp internal/web/static/fonts/{Geologica,Inter}.txt "$program/licenses/"
GOOS=windows GOARCH=amd64 go list -deps -f '{{with .Module}}{{if .Dir}}{{.Path}}|{{.Dir}}{{end}}{{end}}' ./cmd/tracker | sort -u | while IFS='|' read -r module dir; do
  [[ $module == github.com/igor-zatochniy/* ]] && continue
  license=$(find "$dir" -maxdepth 1 \( -iname 'license*' -o -iname 'copying*' \) | head -1)
  [[ -n $license ]] || { echo "No license: $module" >&2; exit 1; }
  cp "$license" "$program/licenses/go/${module//\//_}.txt"
done

echo "Installer and archive"
size=$(du -sk "$program" | cut -f1)
(cd "$here" && makensis -V2 -INPUTCHARSET UTF8 "-DVERSION=$version" "-DSIZE=$size" "-DPROGRAM=$program" "-DOUTPUT=$output/SEO-Revenue-Tracker-$version-setup.exe" installer.nsi)
printf '@start "" "%%~dp0SEO Revenue Tracker.exe" demo\r\n' > "$program/Demo.cmd"
cd "$output"
zip -q -9 -r "SEO-Revenue-Tracker-$version-windows.zip" "SEO Revenue Tracker"
sha256sum SEO-Revenue-Tracker-* | tee SHA256SUMS.txt
