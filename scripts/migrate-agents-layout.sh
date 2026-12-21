#!/usr/bin/env bash
#
# Migrate the notizen Agents tree from the flat layout to <owner>/<repo>:
#
#   <root>/source/Agents/<Category>/<repo>/
#     -> <root>/source/Agents/<Category>/<owner>/<repo>/
#
# for the Specs and Superpowers categories, then repoint repository symlinks
# (specs, docs/superpowers) that still target a flat path.
#
# Nothing is changed unless --apply is given; the default prints the plan.
# The script is idempotent: directories that are not mapped to an owner and
# links that already point at <owner>/<repo> are left alone.
#
# Owners come from, in this order:
#   1. --map OWNER=REPO[,REPO...]
#   2. the origin remote of a scanned repository whose symlink targets the
#      flat directory, when the remote's repo name equals the directory name
# Flat directories without a known owner are reported and left alone.
#
# Before running with --apply:
#   - stop whatever commits the notizen data periodically (e.g. a timer
#     running `notizen commit`), so a half-moved tree is never pushed
#   - pull the notizen data so the move does not conflict with other machines
# On every other machine sharing the data: pull, then run this script there
# as well to repoint its repository symlinks.
#
# Only absolute symlink targets are recognised. Compatible with bash 3.2.

set -euo pipefail

CATEGORIES="Specs Superpowers"
SCAN_DEPTH=8

usage() {
	cat <<'EOF'
Usage: migrate-agents-layout.sh [--apply] [--root DIR] [--map OWNER=REPO[,REPO...]]... [--scan DIR]...

  --apply      perform the changes (default: print the plan only)
  --root DIR   notizen root directory (default: $NOTIZEN_ROOT)
  --map SPEC   owner of one or more flat directories; repeatable
  --scan DIR   directory to search for repository symlinks; repeatable
               (default: every `ghq root --all` entry, when ghq is installed)
EOF
}

die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

warn() {
	printf 'warning: %s\n' "$*" >&2
}

apply=0
root=${NOTIZEN_ROOT:-}
scan_dirs=()
# Lines of "<repo>\t<owner>". A plain string keeps bash 3.2 compatibility.
owner_map=""

map_get() {
	local repo=$1 r o
	while IFS=$'\t' read -r r o; do
		if [ "$r" = "$repo" ]; then
			printf '%s' "$o"
			return 0
		fi
	done <<<"$owner_map"
	return 0
}

is_owner() {
	local name=$1 r o
	while IFS=$'\t' read -r r o; do
		if [ -n "$o" ] && [ "$o" = "$name" ]; then
			return 0
		fi
	done <<<"$owner_map"
	return 1
}

valid_name() {
	case "$1" in
	"" | . | .. | */*) return 1 ;;
	esac
	return 0
}

# map_add REPO OWNER: the first owner registered for a repo wins, so --map
# takes precedence over owners derived from remotes.
map_add() {
	local repo=$1 owner=$2 existing
	valid_name "$repo" || die "invalid repo name: '$repo'"
	valid_name "$owner" || die "invalid owner name: '$owner'"
	existing=$(map_get "$repo")
	if [ -n "$existing" ]; then
		if [ "$existing" != "$owner" ]; then
			warn "$repo: keeping owner $existing, ignoring $owner"
		fi
		return 0
	fi
	owner_map+="$repo"$'\t'"$owner"$'\n'
}

# slug_from_url URL: print "<owner>\t<repo>" for URL and scp-like remotes.
slug_from_url() {
	local u=$1 name rest owner
	u=${u%/}
	u=${u%.git}
	u=${u%/}
	name=${u##*/}
	rest=${u%/*}
	if [ "$rest" = "$u" ]; then
		return 0
	fi
	owner=${rest##*[/:]}
	if valid_name "$owner" && valid_name "$name"; then
		printf '%s\t%s\n' "$owner" "$name"
	fi
}

while [ $# -gt 0 ]; do
	case "$1" in
	--apply)
		apply=1
		shift
		;;
	--root)
		[ $# -ge 2 ] || die "--root needs a directory"
		root=$2
		shift 2
		;;
	--map)
		[ $# -ge 2 ] || die "--map needs OWNER=REPO[,REPO...]"
		case "$2" in
		*=*) ;;
		*) die "invalid --map value '$2' (expected OWNER=REPO[,REPO...])" ;;
		esac
		map_owner=${2%%=*}
		map_repos=${2#*=}
		old_ifs=$IFS
		IFS=,
		for map_repo in $map_repos; do
			IFS=$old_ifs
			map_add "$map_repo" "$map_owner"
		done
		IFS=$old_ifs
		shift 2
		;;
	--scan)
		[ $# -ge 2 ] || die "--scan needs a directory"
		scan_dirs+=("$2")
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		usage >&2
		die "unknown argument: $1"
		;;
	esac
done

[ -n "$root" ] || die "notizen root is not set (use --root or NOTIZEN_ROOT)"
[ -d "$root/source/Agents" ] || die "$root/source/Agents not found"
agents_raw=${root%/}/source/Agents
agents=$(cd "$agents_raw" && pwd -P)

if [ ${#scan_dirs[@]} -eq 0 ] && command -v ghq >/dev/null 2>&1; then
	while IFS= read -r ghq_root; do
		if [ -n "$ghq_root" ]; then
			scan_dirs+=("$ghq_root")
		fi
	done < <(ghq root --all)
fi

# --- Collect repository symlinks that target a flat directory ---------------

flat_links=()
flat_cats=()
flat_names=()

collect_links() {
	local dir=$1 link target rel category rest
	while IFS= read -r -d '' link; do
		target=$(readlink "$link") || continue
		case "$target" in
		"$agents"/*) rel=${target#"$agents"/} ;;
		"$agents_raw"/*) rel=${target#"$agents_raw"/} ;;
		*) continue ;;
		esac
		rel=${rel%/}
		category=${rel%%/*}
		rest=${rel#*/}
		case " $CATEGORIES " in
		*" $category "*) ;;
		*) continue ;;
		esac
		# Skip the category directory itself and <owner>/<repo> targets.
		if [ "$rest" = "$rel" ]; then
			continue
		fi
		case "$rest" in
		*/*) continue ;;
		esac
		flat_links+=("$link")
		flat_cats+=("$category")
		flat_names+=("$rest")
	done < <(find "$dir" -maxdepth "$SCAN_DEPTH" \
		\( -name .git -o -name node_modules -o -name .venv -o -name .direnv \) -prune \
		-o -type l \( -name specs -o -name superpowers \) -print0 2>/dev/null)
}

i=0
while [ "$i" -lt ${#scan_dirs[@]} ]; do
	if [ -d "${scan_dirs[$i]}" ]; then
		collect_links "${scan_dirs[$i]}"
	else
		warn "scan directory not found: ${scan_dirs[$i]}"
	fi
	i=$((i + 1))
done

# Derive owners that --map did not provide from the linking repositories.
i=0
while [ "$i" -lt ${#flat_links[@]} ]; do
	name=${flat_names[$i]}
	link=${flat_links[$i]}
	i=$((i + 1))
	if [ -n "$(map_get "$name")" ]; then
		continue
	fi
	url=$(cd "$(dirname "$link")" && git remote get-url origin 2>/dev/null) || continue
	slug=$(slug_from_url "$url")
	if [ -z "$slug" ]; then
		continue
	fi
	url_owner=${slug%%$'\t'*}
	url_name=${slug#*$'\t'}
	if [ "$url_name" = "$name" ]; then
		map_add "$name" "$url_owner"
		printf 'owner: %s -> %s (from %s)\n' "$name" "$url_owner" "$url"
	else
		warn "$link: origin $url does not match directory name $name; use --map"
	fi
done

# A name used both as a repo and as an owner would nest a tree into itself
# or into an unrelated repo directory.
while IFS=$'\t' read -r map_repo map_owner; do
	if [ -n "$map_repo" ] && is_owner "$map_repo"; then
		die "'$map_repo' is mapped as a repo and used as an owner; move it manually"
	fi
done <<<"$owner_map"

# --- Phase 1: move flat directories under their owner ------------------------

moved=0
relinked=0
problems=0
unmapped=""
planned_dests=""

for category in $CATEGORIES; do
	if [ ! -d "$agents/$category" ]; then
		continue
	fi
	for src in "$agents/$category"/*; do
		name=${src##*/}
		if [ -L "$src" ]; then
			if [ -n "$(map_get "$name")" ]; then
				warn "$src is a symlink; not moved"
				problems=$((problems + 1))
			fi
			continue
		fi
		if [ ! -d "$src" ]; then
			continue
		fi
		owner=$(map_get "$name")
		if [ -z "$owner" ]; then
			if ! is_owner "$name"; then
				unmapped+="  $category/$name"$'\n'
			fi
			continue
		fi
		dest=$agents/$category/$owner/$name
		if [ -e "$dest" ] || [ -L "$dest" ]; then
			warn "$dest already exists; $src not moved"
			problems=$((problems + 1))
			continue
		fi
		printf 'move: %s -> %s\n' "$src" "$dest"
		planned_dests+="$dest"$'\n'
		if [ "$apply" -eq 1 ]; then
			mkdir -p "$agents/$category/$owner"
			mv "$src" "$dest"
		fi
		moved=$((moved + 1))
	done
done

# --- Phase 2: repoint repository symlinks ------------------------------------

is_planned() {
	local dest=$1 line
	while IFS= read -r line; do
		if [ "$line" = "$dest" ]; then
			return 0
		fi
	done <<<"$planned_dests"
	return 1
}

i=0
while [ "$i" -lt ${#flat_links[@]} ]; do
	link=${flat_links[$i]}
	category=${flat_cats[$i]}
	name=${flat_names[$i]}
	i=$((i + 1))
	owner=$(map_get "$name")
	if [ -z "$owner" ]; then
		warn "$link: no owner known for $category/$name; use --map"
		problems=$((problems + 1))
		continue
	fi
	dest=$agents/$category/$owner/$name
	if [ ! -d "$dest" ] && ! { [ "$apply" -eq 0 ] && is_planned "$dest"; }; then
		warn "$link: new target $dest does not exist (pull the notizen data first?)"
		problems=$((problems + 1))
		continue
	fi
	printf 'relink: %s -> %s\n' "$link" "$dest"
	if [ "$apply" -eq 1 ]; then
		ln -sfn "$dest" "$link"
	fi
	relinked=$((relinked + 1))
done

# --- Summary -----------------------------------------------------------------

if [ -n "$unmapped" ]; then
	printf '\nLeft alone (no owner known; use --map OWNER=REPO):\n%s' "$unmapped"
fi

if [ "$apply" -eq 1 ]; then
	printf '\nDone: %d moved, %d relinked, %d problem(s).\n' "$moved" "$relinked" "$problems"
else
	printf '\nDry run: %d to move, %d to relink, %d problem(s). Re-run with --apply to perform.\n' \
		"$moved" "$relinked" "$problems"
fi

if [ "$problems" -gt 0 ]; then
	exit 1
fi
