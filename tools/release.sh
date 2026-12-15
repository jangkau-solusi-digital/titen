#!/usr/bin/env bash
# release.sh: lockstep releases of every titen module under one version, which .config/versions.yaml
# holds along with the list of released modules. See docs/content/docs/contributing/releasing.md.
#
# Usage:
#   release.sh prepare vX.Y.Z   cut branch release/vX.Y.Z with versions.yaml and every go.mod bumped, one commit
#   release.sh api-diff         print incompatible API changes since the last tag
#   release.sh check            fail unless every go.mod requires titen modules at the versions.yaml version
#   release.sh tag [COMMIT]     create the signed tags for the versions.yaml version at COMMIT (default HEAD)
#   release.sh tags             print the tags for the versions.yaml version
#   release.sh version          print the versions.yaml version
#   release.sh --help           show this help
#
# Environment:
#   BASE                       tag api-diff compares against (default: the last release tag)
#   STRICT=1                   api-diff exits 1 when it finds incompatible changes
#   RELEASE_SIGNING_KEY_FILE   SSH key that signs the tags (default: the caller's git signing setup)
#   GIT_AUTHOR_NAME/EMAIL      identity of the release commit and tags
#
# Exit codes: 0 done, 1 the release step failed, 2 bad usage.
# Needs: git, multimod and apidiff (`make release-tools`), GNU sed. The Makefile runs it in the Go container
# (`make release-prepare VERSION=v0.2.0`, `make api-diff`, ...); `version` and `tags` also run on a plain host.
set -euo pipefail

readonly MODULE_PREFIX=github.com/jangkau-solusi-digital/titen
readonly VERSIONS=.config/versions.yaml
readonly MODULE_SET=titen
readonly TAG_GLOB='v[0-9]*.[0-9]*.[0-9]*'
readonly SEMVER_RE='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'

# Scratch directory of api-diff, removed by the EXIT trap if api-diff fails halfway.
TMP_DIR=""

log() { echo "release: $*" >&2; }

die() {
	log "$*"
	exit 1
}

usage_error() {
	log "$*"
	log "usage: release.sh prepare vX.Y.Z | api-diff | check | tag [COMMIT] | tags | version (see --help)"
	exit 2
}

usage() {
	# The header above is the help text: print the comment block, without the leading "# ".
	sed -n '2,/^set -euo pipefail/p' "$0" | sed '$d; s/^# \{0,1\}//'
}

cleanup() {
	if [[ -z $TMP_DIR ]]; then
		return
	fi
	# The base worktree may not exist yet when api-diff failed before creating it.
	git worktree remove --force "$TMP_DIR/base" 2>/dev/null || true
	rm -rf -- "$TMP_DIR"
	TMP_DIR=""
}

# verify checks versions.yaml with multimod: valid versions, and every module in the repo listed exactly once.
verify() {
	local out
	if ! out=$(multimod verify --versioning-file "$VERSIONS" 2>&1); then
		die "versions.yaml: $(grep -vE '^(Using|PASS|Finished)' <<<"$out")"
	fi
}

# modules prints the released module paths, one per line: every list item under module-sets, stopping at
# excluded-modules, which holds the modules that are never released.
modules() {
	awk '/^excluded-modules:/ {exit} $1 == "-" && $2 ~ /^github\.com\/jangkau-solusi-digital\/titen/ {print $2}' "$VERSIONS"
}

# version prints the version of the first module set (there is only one, titen).
version() {
	sed -n 's/^    version: *//p' "$VERSIONS" | head -n 1
}

# dir_of maps a module path to its directory: github.com/jangkau-solusi-digital/titen/http/server -> ./http/server
dir_of() {
	local module=$1
	echo ".${module#"$MODULE_PREFIX"}"
}

# tag_of maps a module path and version to its tag: root -> v0.2.0, http/server -> http/server/v0.2.0
tag_of() {
	local module=$1 release_version=$2
	local dir=${module#"$MODULE_PREFIX"}
	echo "${dir#/}${dir:+/}$release_version"
}

last_tag() {
	# No tag yet is a normal state before the first release.
	git describe --tags --abbrev=0 --match "$TAG_GLOB" HEAD 2>/dev/null || true
}

tag_exists() {
	local tag=$1
	git rev-parse -q --verify "refs/tags/$tag" >/dev/null
}

set_git_identity() {
	git config --global user.name "${GIT_AUTHOR_NAME:-titen release}"
	git config --global user.email "${GIT_AUTHOR_EMAIL:-release@jangkau-solusi-digital.invalid}"
}

# diff_module prints a module's incompatible API changes since base; returns 1 if any, or if export fails.
# GOWORK=off loads each module on its own, so the root module doesn't pick up nested ones.
diff_module() {
	local module=$1 base=$2
	local dir api_file out
	dir=$(dir_of "$module")
	api_file="$TMP_DIR/$(tr / _ <<<"$dir")"

	if [[ ! -f $TMP_DIR/base/$dir/go.mod ]]; then
		echo "## $module: new module"
		return 0
	fi
	if ! out=$(cd "$TMP_DIR/base/$dir" && GOWORK=off apidiff -m -w "$api_file.old" "$module" 2>&1); then
		printf '## %s: export at %s failed\n%s\n' "$module" "$base" "$out"
		return 1
	fi
	if ! out=$(cd "$dir" && GOWORK=off apidiff -m -w "$api_file.new" "$module" 2>&1); then
		printf '## %s: export failed\n%s\n' "$module" "$out"
		return 1
	fi

	out=$(apidiff -m -incompatible "$api_file.old" "$api_file.new")
	if [[ -n $out ]]; then
		printf '## %s (%s -> HEAD): incompatible changes\n%s\n' "$module" "$base" "$out"
		return 1
	fi
}

cmd_version() {
	version
}

cmd_tags() {
	local release_version module
	release_version=$(version)
	while IFS= read -r module; do
		tag_of "$module" "$release_version"
	done < <(modules)
}

# cmd_api_diff exports the API of every released module at BASE and at the working tree and prints the
# incompatible changes.
cmd_api_diff() {
	local base=${BASE:-$(last_tag)} strict=${STRICT:-0}
	local module broken=0
	verify
	if [[ -z $base ]]; then
		echo "api-diff: no release tag yet, nothing to compare"
		return 0
	fi

	TMP_DIR=$(mktemp -d)
	# Checked by hand: prepare calls this function from an `if`, where set -e is off.
	if ! git worktree add -q --detach "$TMP_DIR/base" "$base"; then
		die "can't check out $base"
	fi
	while IFS= read -r module; do
		if ! diff_module "$module" "$base"; then
			broken=1
		fi
	done < <(modules)
	cleanup

	if ((broken == 0)); then
		echo "api-diff: no incompatible API changes since $base"
		return 0
	fi
	echo "api-diff: incompatible API changes since $base"
	if [[ $strict == 1 ]]; then
		return 1
	fi
}

# cmd_check fails when a go.mod requires a titen module at anything but the versions.yaml version
# (a release commit that skipped `prepare`, or a module missing from versions.yaml).
cmd_check() {
	local release_version mismatched
	release_version=$(version)
	verify

	# A titen requirement at another version, or nothing when all match (grep -v then exits 1).
	mismatched=$(grep -rhoE --include=go.mod "^[[:space:]]*$MODULE_PREFIX(/[^ ]*)? v[^ ]+" . |
		grep -v " $release_version\$" || true)
	if [[ -n $mismatched ]]; then
		die "go.mod files require titen modules at versions other than $release_version:"$'\n'"$mismatched"
	fi
	echo "release: every go.mod requires titen $release_version"
}

# check_api_for_release runs api-diff against the last tag. A patch release must not contain incompatible API
# changes; a minor or major one may (pre-1.0), and they get listed.
check_api_for_release() {
	local release_version=$1
	local base
	base=$(last_tag)

	if [[ -n $base && ${base%.*} == "${release_version%.*}" ]]; then
		echo "release: $release_version is a patch release of $base, checking the API stays compatible"
		if ! STRICT=1 BASE="$base" cmd_api_diff; then
			die "patch releases can't break the API; release a minor version instead"
		fi
		return 0
	fi
	BASE="$base" cmd_api_diff
}

# bump_versions commits versions.yaml and every go.mod at release_version as a single commit.
bump_versions() {
	local release_version=$1
	# GNU sed: replace only the first "version:" line, the titen module set's.
	sed -i "0,/^    version: .*/s//    version: $release_version/" "$VERSIONS"
	git commit -q --no-verify -m "chore(release): $release_version" "$VERSIONS"
	verify
	multimod prerelease --versioning-file "$VERSIONS" --module-set-names "$MODULE_SET" \
		--commit-to-different-branch=false
	# multimod commits the go.mod bumps separately: squash both commits into one.
	git reset -q --soft HEAD~2
	git commit -q --no-verify -m "chore(release): $release_version"
}

# cmd_prepare creates branch release/<version> from the current commit with every version bumped and tidied.
cmd_prepare() {
	local release_version=$1
	if [[ ! $release_version =~ $SEMVER_RE ]]; then
		usage_error "prepare needs a version like v0.2.0, got '$release_version'"
	fi
	if ((BASH_REMATCH[1] > 1)); then
		die "$release_version needs /v${BASH_REMATCH[1]} module paths; see the releasing guide before going there"
	fi
	if [[ -n $(git status --porcelain) ]]; then
		die "working tree is not clean"
	fi
	if tag_exists "$release_version"; then
		die "tag $release_version already exists"
	fi

	check_api_for_release "$release_version"
	set_git_identity
	git switch -q -c "release/$release_version"
	bump_versions "$release_version"
	cmd_check
	git --no-pager show --stat --format='%h %s' HEAD
	echo "release: branch release/$release_version is ready; push it and open a PR"
}

# cmd_tag creates the annotated, signed tags multimod derives from versions.yaml.
cmd_tag() {
	local commit=$1
	local release_version
	release_version=$(version)
	cmd_check
	if tag_exists "$release_version"; then
		die "tag $release_version already exists"
	fi

	set_git_identity
	if [[ -n ${RELEASE_SIGNING_KEY_FILE:-} ]]; then
		git config --global gpg.format ssh
		git config --global user.signingkey "$RELEASE_SIGNING_KEY_FILE"
	fi
	multimod tag --versioning-file "$VERSIONS" --module-set-name "$MODULE_SET" \
		--commit-hash "$(git rev-parse "$commit")" --print-tags
}

main() {
	local command=${1:-}
	if [[ $command == -h || $command == --help ]]; then
		usage
		exit 0
	fi

	trap cleanup EXIT
	# The repo is bind-mounted from the host, so its owner differs from the container user.
	export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*'
	cd "$(git rev-parse --show-toplevel)"

	case "$command" in
	prepare) cmd_prepare "${2:-}" ;;
	api-diff) cmd_api_diff ;;
	check) cmd_check ;;
	tag) cmd_tag "${2:-HEAD}" ;;
	tags) cmd_tags ;;
	version) cmd_version ;;
	"") usage_error "missing command" ;;
	*) usage_error "unknown command: $command" ;;
	esac
}

main "$@"
