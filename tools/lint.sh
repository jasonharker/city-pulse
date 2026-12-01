#!/bin/sh
# Static analysis, per the THALES Static Analysis Standard.
#
#   tools/lint.sh          every check, each in its Jenkins image via docker
#   tools/lint.sh CHECK    one check, with its tools on PATH (what Jenkins runs)
#
# CHECK is go, py, js, secrets or deps. The images and versions live in the
# Jenkinsfile only; the no-argument form reads them from there.
set -eu
cd "$(dirname "$0")/.."

# Container that runs each check, as named in the Jenkinsfile pod.
container() {
  case $1 in
  go) echo golangci-lint ;;
  py) echo python ;;
  js) echo node ;;
  secrets) echo gitleaks ;;
  deps) echo trivy ;;
  *) return 1 ;;
  esac
}

check_go() {
  golangci-lint run ./...
  (cd tools/devdb && golangci-lint run ./...)
  go run mvdan.cc/sh/v3/cmd/shfmt@v3.15.0 -d -i 2 tools/lint.sh
}

check_py() {
  python -m venv /tmp/lint-venv
  /tmp/lint-venv/bin/pip install -q --no-deps --require-hashes -r tools/lint/requirements.txt
  PATH=/tmp/lint-venv/bin:$PATH
  sqlfluff lint internal/store/migrations
  yamllint -s .
  hadolint Dockerfile
  shellcheck tools/lint.sh
  semgrep scan --config p/default --metrics=off --error --quiet --sarif-output=semgrep.sarif
}

check_js() {
  npm ci --ignore-scripts --no-audit --no-fund --loglevel=error
  PATH=$PWD/node_modules/.bin:$PATH
  eslint .
  prettier --check '**/*.{js,json,jsonc}'
  tsc -p tsconfig.json
  markdownlint-cli2
}

check_secrets() {
  # The checkout is owned by another uid than this container's; git refuses it without this.
  export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
  # gitleaks passes when it can see no history at all; fail closed instead.
  git rev-parse --verify -q HEAD >/dev/null || {
    echo "secrets: no git history here to scan" >&2
    return 1
  }
  gitleaks git --redact --no-banner .
}

check_deps() {
  set -- --scanners vuln,misconfig --severity HIGH,CRITICAL
  trivy fs "$@" --quiet --format sarif --output trivy-fs.sarif .
  trivy fs "$@" --quiet --exit-code 1 .
}

if [ $# -eq 1 ]; then
  container "$1" >/dev/null || {
    echo "unknown check: $1" >&2
    exit 2
  }
  "check_$1"
  exit
fi

# In a worktree, .git points into the main checkout's; mount that at the same path.
common=$(git rev-parse --path-format=absolute --git-common-dir)
failed=
for check in go py js secrets deps; do
  name=$(container "$check")
  image=$(awk -v n="$name" '$0 ~ "- name: " n "$" { getline; sub(/.*image: */, ""); print; exit }' Jenkinsfile)
  echo "== $check ($image)"
  docker run --rm -v "$PWD:/src" -v "$common:$common" -w /src -u "$(id -u):$(id -g)" -e HOME=/tmp \
    --entrypoint sh "$image" tools/lint.sh "$check" || failed="$failed $check"
done
[ -z "$failed" ] || {
  echo "failed:$failed" >&2
  exit 1
}
