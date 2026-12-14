#!/usr/bin/env bash
set -euo pipefail
: "${AXON_TEST_HOME:?test home required}"
export HOME="$AXON_TEST_HOME" SHELL=/bin/bash
export AXONCODE_PREFIX="$HOME/my tools"
mkdir -p "$HOME/mock"
cat > "$HOME/mock/uname" <<'EOF'
#!/bin/bash
case "$1" in
  -s) echo Linux ;;
  -m) echo x86_64 ;;
esac
EOF
cat > "$HOME/mock/curl" <<'EOF'
#!/bin/bash
set -eu
base=https://github.com/Lzcwbcgs/AxonCode/releases/download/v1.2.3
while [ $# -gt 0 ]; do
    case "$1" in
        https://*) url=$1 ;;
        -o) shift; out=$1 ;;
    esac
    shift
done
case "$url" in
    https://api.github.com/repos/Lzcwbcgs/AxonCode/releases/latest) [ -z "${LIMITED:-}" ] || exit 22; echo '{"tag_name":"v1.2.3"}' > "$out" ;;
    https://github.com/Lzcwbcgs/AxonCode/releases/latest) echo 'https://github.com/Lzcwbcgs/AxonCode/releases/tag/v1.2.3' ;;
    "$base/$asset") cp "$HOME/$asset" "$out" ;;
    "$base/checksums.txt") cp "$HOME/checksums.txt" "$out" ;;
    *) exit 22 ;;
esac
EOF
chmod +x "$HOME/mock/"*
export PATH="$HOME/mock:$PATH"
export asset=axoncode_1.2.3_linux_amd64.tar.gz
printf '#!/bin/bash\necho "AxonCode 1.2.3"\n' > "$HOME/axoncode"
tar -czf "$HOME/$asset" -C "$HOME" axoncode
if command -v sha256sum >/dev/null; then
    hash=$(sha256sum < "$HOME/$asset" | awk '{print $1}')
else
    hash=$(shasum -a 256 < "$HOME/$asset" | awk '{print $1}')
fi
echo "$hash  $asset" > "$HOME/checksums.txt"
bash scripts/install.sh
LIMITED=1 bash scripts/install.sh
source "$HOME/.bashrc"
[[ $(axoncode --version) == 'AxonCode 1.2.3' ]]
[[ -f "$AXONCODE_PREFIX/bin/axoncode.managed" ]]
[[ $(grep -cF 'export PATH=' "$HOME/.bashrc") == 1 ]]
for manifest in "$hash  $asset.extra" "0000  $asset" ""; do
    echo "$manifest" > "$HOME/checksums.txt"
    if bash scripts/install.sh; then exit 1; fi
    [[ $(axoncode --version) == 'AxonCode 1.2.3' ]]
done
