#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Do the tests catch real bugs? This script breaks a security rule on purpose,
# in a throw-away copy of the code, and fails when the tests stay green.
# Run it in the development toolbox: scripts/dev bash scripts/mutation-check.sh
#
# MUTATION_JOBS sets how many mutations run at once, each in its own copy (default 4).
# MUTATION_CHANGED names a file that lists changed paths, one per line; then only the
# mutations those paths can affect run. That mode is for builders: main and CI always
# run every mutation (spec 037).
# MUTATION_SHARD=k/n runs only the k-th of n shares: every n-th mutation of this file, from the
# k-th on. The n shares together hold every mutation exactly once; CI runs them side by side,
# each on a runner of its own, so each fits a runner's time and disk.
# MUTATION_APPLY_ONLY=1 runs no test: it checks that every mutation still applies to the code
# as it is, and that the package of each mutated Go file still builds with it, which CI does on
# every change, so a mutation that a change of the code left behind is found before the nightly
# run. Building every package takes over half an hour; MUTATION_BUILD_CHANGED (a file of
# changed paths) builds only the packages that hold one, and MUTATION_BUILD_BEFORE (an earlier
# copy of this script) also the mutations that are new or changed since. CI passes both.
# MUTATION_MIN_FREE_MB (default 4096): when the disk of Go's build cache has less free room
# than this, the run waits for the mutations under way and empties the cache. Each mutation
# compiles its own variant of the code into the cache, and a full run filled a runner's disk.
set -uo pipefail

src=$(pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
survived=0
jobs_max=${MUTATION_JOBS:-4}
changed_list=${MUTATION_CHANGED:-}
# A list that cannot be read would select nothing, and nothing caught reads like a pass.
if [ -n "$changed_list" ] && [ ! -r "$changed_list" ]; then
  echo "MUTATION_CHANGED names $changed_list, which cannot be read" >&2
  exit 2
fi
shard=${MUTATION_SHARD:-1/1}
shard_index=${shard%/*}
shard_count=${shard#*/}
if ! [[ "$shard" =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] || [ "$shard_index" -gt "$shard_count" ]; then
  echo "MUTATION_SHARD is $shard; it must be k/n with 1 <= k <= n" >&2
  exit 2
fi
build_changed=${MUTATION_BUILD_CHANGED:-}
build_before=${MUTATION_BUILD_BEFORE:-}
for list in "$build_changed" "$build_before"; do
  if [ -n "$list" ] && [ ! -r "$list" ]; then
    echo "MUTATION_BUILD_CHANGED or MUTATION_BUILD_BEFORE names $list, which cannot be read" >&2
    exit 2
  fi
done
min_free_mb=${MUTATION_MIN_FREE_MB:-4096}
if ! [[ "$min_free_mb" =~ ^[0-9]+$ ]]; then
  echo "MUTATION_MIN_FREE_MB is $min_free_mb; it must be a number of megabytes" >&2
  exit 2
fi
count=0
ran=0
go_cache=
declare -a kinds names files exprs argv

# apply <file> <expression on s>: changes a file, and fails when nothing changed or when any
# text that a replace or replaceAll looks for is not in the file: a chain of replaces of which
# one no longer matches would otherwise test a weaker mutation without a word.
apply() {
  node -e '
    const fs = require("fs");
    const [file, expr] = process.argv.slice(1);
    for (const method of ["replace", "replaceAll"]) {
      const original = String.prototype[method];
      String.prototype[method] = function (pattern, ...rest) {
        if (typeof pattern === "string" && !this.includes(pattern)) {
          console.error(method + " finds no " + JSON.stringify(pattern.slice(0, 80)));
          process.exit(3);
        }
        return original.call(this, pattern, ...rest);
      };
    }
    const s = fs.readFileSync(file, "utf8");
    const out = eval(expr);
    if (out === s) { console.error("mutation did not change the file"); process.exit(3); }
    fs.writeFileSync(file, out);
  ' "$1" "$2"
}

# mutate_web <name> <file below web> <expression on s> <test file>: queues a frontend mutation.
mutate_web() {
  queue web "$1" "$2" "$3" "$4"
}

# mutate_collab <name> <file below collab> <expression on s> <test file>: queues a mutation of
# the service for editing together.
mutate_collab() {
  queue collab "$1" "$2" "$3" "$4"
}

# mutate <name> <file> <expression on s> <go test args...>: queues a Go mutation.
mutate() {
  local name=$1 file=$2 expr=$3
  shift 3
  queue go "$name" "$file" "$expr" "$@"
}

# queue <kind> <name> <file> <expression> <args...>: keeps a mutation for the run at the end.
queue() {
  kinds[count]=$1
  names[count]=$2
  files[count]=$3
  exprs[count]=$4
  shift 4
  argv[count]=$(printf '%q ' "$@")
  count=$((count + 1))
}

# needed <index>: whether a mutation must run. Every mutation runs unless MUTATION_CHANGED is
# set. With a list, a mutation runs when a changed path sits in the folder of the mutated file
# or of its tests, and every mutation runs when this script or a shared test helper changed.
needed() {
  local i=$1 path dir
  [ -z "$changed_list" ] && return 0
  dir=$(dirname "${files[i]}")
  [ "${kinds[i]}" = web ] && dir="web/$dir"
  [ "${kinds[i]}" = collab ] && dir="collab/$dir"
  local -a args
  eval "args=(${argv[i]})"
  while IFS= read -r path; do
    [ -z "$path" ] && continue
    case "$path" in
      scripts/mutation-check.sh | internal/testutil/* | web/src/test/*) return 0 ;;
    esac
    [ "$(dirname "$path")" = "$dir" ] && return 0
    local a
    for a in "${args[@]}"; do
      case "$a" in
        ./*/) [ "$(dirname "$path")/" = "${a#./}" ] && return 0 ;;
        *.test.ts | *.test.tsx) [ "$path" = "web/$a" ] && return 0 ;;
        *.test.mjs) [ "$path" = "collab/$a" ] && return 0 ;;
      esac
    done
  done <"$changed_list"
  return 1
}

# take_snapshot: copies the code once, before any mutation starts, so every mutation tests the
# same tree even when the working tree changes during a run. The installed packages of the web
# app are linked, not copied: they are large and do not change within a run.
snapshot="$work/snapshot"
take_snapshot() {
  mkdir -p "$snapshot/repo" "$snapshot/web"
  tar -C "$src" --exclude=./web --exclude=./collab --exclude=./bin --exclude=./.git -cf - . | tar -C "$snapshot/repo" -xf -
  tar -C "$src/web" --exclude=./node_modules --exclude=./e2e --exclude=./test-results -cf - . | tar -C "$snapshot/web" -xf -
  mkdir -p "$snapshot/collab"
  tar -C "$src/collab" --exclude=./node_modules -cf - . | tar -C "$snapshot/collab" -xf -
}

# run_collab <index> <folder>: one mutation of the collab service in its own copy.
run_collab() {
  local i=$1 dir=$2
  mkdir -p "$dir/collab"
  tar -C "$snapshot/collab" -cf - . | tar -C "$dir/collab" -xf -
  ln -s "$src/collab/node_modules" "$dir/collab/node_modules"
  if ! apply "$dir/collab/${files[i]}" "${exprs[i]}" 2>/dev/null; then
    echo "BROKEN  ${names[i]} (the mutation no longer applies; update this script)"
    return
  fi
  local -a args
  eval "args=(${argv[i]})"
  if (cd "$dir/collab" && timeout 300 node --test "${args[@]}" >"$dir/out.txt" 2>&1); then
    echo "MISSED  ${names[i]}"
  elif grep -a -q -E '^# fail [1-9]' "$dir/out.txt"; then
    echo "caught  ${names[i]}"
  else
    echo "BROKEN  ${names[i]} (no test failed: $(grep -a -m1 . "$dir/out.txt"))"
  fi
}

# run_web <index> <folder>: one frontend mutation in its own copy; prints one result line.
run_web() {
  local i=$1 dir=$2
  mkdir -p "$dir/web"
  tar -C "$snapshot/web" -cf - . | tar -C "$dir/web" -xf -
  ln -s "$src/web/node_modules" "$dir/web/node_modules"
  # The form's checks read the table of cases they share with Go (spec 074, TPL-325).
  ln -s "$snapshot/repo/internal" "$dir/internal"
  if ! apply "$dir/web/${files[i]}" "${exprs[i]}" 2>/dev/null; then
    echo "BROKEN  ${names[i]} (the mutation no longer applies; update this script)"
    return
  fi
  local -a args
  eval "args=(${argv[i]})"
  if (cd "$dir/web" && npx vitest run "${args[@]}" >"$dir/out.txt" 2>&1); then
    echo "MISSED  ${names[i]}"
  elif grep -a -q -E 'Tests .*failed' "$dir/out.txt"; then
    echo "caught  ${names[i]}"
  else
    echo "BROKEN  ${names[i]} (no test failed: $(grep -a -m1 . "$dir/out.txt"))"
  fi
}

# run_go <index> <folder>: one Go mutation in its own copy; prints one result line.
run_go() {
  local i=$1 dir=$2
  mkdir -p "$dir/repo"
  tar -C "$snapshot/repo" -cf - . | tar -C "$dir/repo" -xf -
  if ! apply "$dir/repo/${files[i]}" "${exprs[i]}" 2>/dev/null; then
    echo "BROKEN  ${names[i]} (the mutation no longer applies; update this script)"
    return
  fi
  # A mutation that does not compile proves nothing, so it must not count as caught.
  if ! (cd "$dir/repo" && go vet ./internal/... >"$dir/out.txt" 2>&1); then
    echo "BROKEN  ${names[i]} (the mutated code does not compile: $(grep -a -m1 -E '\.go:' "$dir/out.txt"))"
    return
  fi
  local -a args
  eval "args=(${argv[i]})"
  # A long limit, so a package slowed by runs beside it fails on a test, not on the clock.
  if (cd "$dir/repo" && go test -count=1 -timeout=30m "${args[@]}" >"$dir/out.txt" 2>&1); then
    echo "MISSED  ${names[i]}"
  elif failed=$(grep -a -m1 -E '^--- FAIL' "$dir/out.txt"); then
    echo "caught  ${names[i]}: $failed"
  else
    echo "BROKEN  ${names[i]} (no test failed: $(grep -a -m1 . "$dir/out.txt"))"
  fi
}

# run_one <index>: runs a mutation and leaves its result line in a file, then cleans its copy.
run_one() {
  local i=$1 dir="$work/job-$1"
  mkdir -p "$dir"
  if [ "${kinds[i]}" = web ]; then
    run_web "$i" "$dir" >"$work/result-$i.tmp"
  elif [ "${kinds[i]}" = collab ]; then
    run_collab "$i" "$dir" >"$work/result-$i.tmp"
  else
    run_go "$i" "$dir" >"$work/result-$i.tmp"
  fi
  rm -rf "$dir"
  mv "$work/result-$i.tmp" "$work/result-$i"
}

# check_applies: applies every picked mutation to a copy of its file, without a test, and
# prints a BROKEN line for each that no longer applies, then one for each mutated Go file whose
# package no longer builds. Sets ran and survived.
check_applies() {
  local i path
  local -a to_build=()
  ran=0
  for ((i = 0; i < count; i++)); do
    if ! in_shard "$i" || ! needed "$i"; then continue; fi
    ran=$((ran + 1))
    case "${kinds[i]}" in
      web) path="$src/web/${files[i]}" ;;
      collab) path="$src/collab/${files[i]}" ;;
      *) path="$src/${files[i]}" ;;
    esac
    if ! cp "$path" "$work/applies-$i" 2>/dev/null || ! apply "$work/applies-$i" "${exprs[i]}" 2>"$work/why"; then
      echo "BROKEN  ${names[i]} (the mutation no longer applies; update this script: $(head -c 160 "$work/why"))"
      survived=$((survived + 1))
    elif must_build "$i"; then
      to_build+=("$i")
    fi
  done
  [ "${#to_build[@]}" -gt 0 ] || return 0
  build_mutants "${to_build[@]}"
  for i in "${to_build[@]}"; do
    [ -e "$work/built-$i" ] && continue
    # The compiler names the mutated copy by its overlay path, which does not end in .go.
    echo "BROKEN  ${names[i]} (the mutated code does not compile: $(grep -a -m1 -E ':[0-9]+:[0-9]+: ' "$work/build-$i" | sed 's|^.*/applies-[0-9]*|'"${files[i]}"'|'))"
    survived=$((survived + 1))
  done
}

# must_build <index>: whether the apply-only check builds the package of a mutation. Only a Go
# file that a build reads counts; a test file is left out of a build. A full run counts a
# mutation that does not compile as broken, so the check finds it before the night. Building
# every one takes over half an hour, so with MUTATION_BUILD_CHANGED only those whose package
# holds a changed path are built, and with MUTATION_BUILD_BEFORE also those that are new or
# changed since that copy of this script. A package that breaks a mutation from elsewhere, by
# changing what it exports, is then found by the nightly run.
must_build() {
  local i=$1 dir path
  [ "${kinds[i]}" = go ] && [[ "${files[i]}" == *.go ]] && [[ "${files[i]}" != *_test.go ]] || return 1
  [ -z "$build_changed" ] && return 0
  [ -n "${changed_mutations[${names[i]}]:-}" ] && return 0
  dir=$(dirname "${files[i]}")
  while IFS= read -r path; do
    [ "$(dirname "$path")" = "$dir" ] && return 0
  done <"$build_changed"
  return 1
}

# build_mutants <index...>: builds the package of each mutated Go file with its mutated copy in
# place, at most MUTATION_JOBS at once, through an overlay rather than a copy of the tree, and
# marks each that builds with a file built-<index>.
build_mutants() {
  local i running=0
  for i in "$@"; do
    if [ "$running" -ge "$jobs_max" ]; then
      wait -n
      running=$((running - 1))
    fi
    (
      printf '{"Replace":{"%s":"%s"}}' "$src/${files[i]}" "$work/applies-$i" >"$work/overlay-$i.json"
      cd "$src" && go build -overlay="$work/overlay-$i.json" -o /dev/null "./$(dirname "${files[i]}")/" \
        >"$work/build-$i" 2>&1 && touch "$work/built-$i"
    ) &
    running=$((running + 1))
  done
  wait
}

# read_changed_mutations: fills changed_mutations with the names of the mutations that are new
# or changed since the copy of this script that MUTATION_BUILD_BEFORE names.
declare -A changed_mutations=()
read_changed_mutations() {
  local name
  [ -n "$build_before" ] || return 0
  while IFS= read -r name; do
    changed_mutations[$name]=1
  done < <(comm -13 <(mutation_blocks <"$build_before" | sort) <(mutation_blocks <"$0" | sort) |
    sed -E 's/^mutate(_web|_collab)? "([^"]*)".*/\2/')
}

# mutation_blocks: prints each mutation of a copy of this script on one line, joined with its
# continuation lines.
mutation_blocks() {
  awk '
    /^mutate(_web|_collab)? "/ { if (block != "") print block; block = $0; open = /\\$/; next }
    open { block = block " " $0; open = /\\$/; next }
    { if (block != "") print block; block = "" }
    END { if (block != "") print block }
  '
}

# in_shard <index>: whether a mutation belongs to the share MUTATION_SHARD names.
in_shard() {
  [ $(($1 % shard_count)) -eq $((shard_index - 1)) ]
}

# free_mb: the free room, in megabytes, on the disk of Go's build cache.
free_mb() {
  df -Pm "$go_cache" | awk 'NR == 2 { print $4 }'
}

# has_room: whether that disk still has MUTATION_MIN_FREE_MB free.
has_room() {
  [ "$(free_mb)" -ge "$min_free_mb" ]
}

# empty_go_cache: empties Go's build cache while no mutation runs; fails when the disk is still
# short of room, as then the next mutations would fill it anyway.
empty_go_cache() {
  local before
  before=$(free_mb)
  go clean -cache
  echo "running on with Go's build cache emptied: $before MB were free, $(free_mb) MB are now"
  has_room || {
    echo "the disk has less than $min_free_mb MB free even with Go's build cache empty" >&2
    return 1
  }
}

# finish_mutations: runs the queued mutations, at most MUTATION_JOBS at once, and prints the
# results in the order of this file as soon as they are known. Sets survived.
finish_mutations() {
  local next=0 printed=0 running=0 line
  local -a picked=()
  local i
  for ((i = 0; i < count; i++)); do
    if in_shard "$i" && needed "$i"; then picked+=("$i"); fi
  done
  ran=${#picked[@]}
  if [ -n "$changed_list" ]; then
    echo "running $ran of $count mutations for the changed paths in $changed_list"
  fi
  if [ "$shard_count" -gt 1 ]; then
    echo "running $ran of $count mutations: share $shard_index of $shard_count"
  fi
  if ! go_cache=$(go env GOCACHE) || ! mkdir -p "$go_cache"; then
    echo "Go's build cache cannot be found" >&2
    exit 2
  fi
  take_snapshot
  while [ "$printed" -lt "${#picked[@]}" ]; do
    while [ "$printed" -lt "${#picked[@]}" ] && [ -f "$work/result-${picked[printed]}" ]; do
      line=$(cat "$work/result-${picked[printed]}")
      echo "$line"
      case "$line" in
        caught*) ;;
        *) survived=$((survived + 1)) ;;
      esac
      printed=$((printed + 1))
    done
    # Results first, so the lines of the mutations already run are printed even when the disk
    # cannot be cleared.
    if [ "$next" -lt "${#picked[@]}" ] && ! has_room; then
      wait
      running=0
      empty_go_cache || exit 2
      continue
    fi
    while [ "$next" -lt "${#picked[@]}" ] && [ "$running" -lt "$jobs_max" ]; do
      run_one "${picked[next]}" &
      next=$((next + 1))
      running=$((running + 1))
    done
    if [ "$running" -gt 0 ] && [ "$printed" -lt "${#picked[@]}" ]; then
      wait -n
      running=$((running - 1))
    fi
  done
  wait
}

perms=./internal/permissions/
app=./internal/app/

mutate "Evaluate ignores view restrictions" internal/permissions/evaluate.go \
  's.replace("in.User.matchesAny(level.Subjects), true)", "true, true)")' $perms
mutate "Evaluate ignores edit restrictions" internal/permissions/evaluate.go \
  's.replace("in.User.matchesAny(p.EditSubjects), false)", "true, false)")' $perms
mutate "guests count as all members" internal/permissions/evaluate.go \
  's.replace(`return u.Type == "member"`, "return true")' $perms
mutate "archived spaces stay writable" internal/permissions/evaluate.go \
  's.replace(`in.Space.Status != "archived", false)`, "true, false)")' $perms
mutate "others can read unpublished pages" internal/permissions/evaluate.go \
  's.replace(`p.Status != "draft" || p.CreatedBy == in.User.ID, true)`, "true, true)")' $perms
mutate "SQL: restrictions hide nothing" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("HAVING NOT bool_or(", "HAVING false AND NOT bool_or(")' $perms
mutate "SQL: guests count as all members" internal/db/migrations/0010_people.sql \
  's.replace(`(g.subject_type = '"'"'all_members'"'"' AND x.type = '"'"'member'"'"')`, `(g.subject_type = '"'"'all_members'"'"')`)' $perms
mutate "reading a page skips the check" internal/pages/pages.go \
  's.replace("\tviewErr := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil)\n", "\tviewErr := error(nil)\n")' $app -run '^(TestADatabaseOnlyOpensForThoseWhoMaySeeIt|TestANamedApproverCanReadAnUnpublishedPage|TestAPageTheAccountCannotSeeStopsTheRun|TestARestoreBelowAnArchivedPageCannotDropARestriction|TestAdministratorsHaveNoContentAccessUntilRecovery|TestAllowingAccessNamesEveryLevelAndNeedsThemAll|TestAnApprovedInvitationGoesThroughTheQueueWithoutTheContent|TestAskingForAccessReachesSomeoneWhoMayGrantIt|TestDeleteRestoreAndPurge|TestDeletingAPageTakesArchivedPagesBelowItAlong|TestDeletingAParentAloneIsRefusedSoNothingFallsOpen|TestEveryObjectRouteIsProtected|TestGroups|TestMoveToAnotherSpaceTakesTheBranchAlong|TestRestrictionsAcrossTreeSearchFavouritesAndExport|TestSeveralWordFilesWaitUnderARestrictedPage|TestSharingOnlyNotifies|TestSpaceKeepsAnAdministratorAndGuestsAreNotMembers|TestStarterTemplatesAreThereAndCanBeHidden|TestUnpublishedPageIsPrivate)$'
mutate "downloads skip the check" internal/attachments/versions.go \
  's.replace("if err := s.perms.RequirePage(ctx, s.pool, c.UserID, a.PageID, permissions.ActionPageView, uuid.Nil); err != nil {\n\t\treturn a, false, err\n\t}\n\tp, err := s.pinsFor", "p, err := s.pinsFor")' $app -run '^(TestAFileAnswersNotModifiedButStillChecksAccess|TestAFileMovesAcrossSpacesAndFollowsTheRulesOfItsNewPage|TestAnOfficeFileOpensAsPDFThroughTheHelper|TestAttachmentsNeverTrustAFile|TestEveryObjectRouteIsProtected|TestTemplateFilesFollowTheRuleOfTheTemplate)$'
mutate "any member can import a font" internal/httpapi/handlers_appearance.go \
  's.replace("admin := SessionOnly(Permission(identity.PermAdministrator))", "admin := SessionOnly(Permission(identity.PermUseProduct))")' $app -run '^(TestAdministratorImportsReplacesAndRemovesAFont|TestRouteTableIsDocumented|TestTheAPIDescriptionMatchesTheRoutes)$'
mutate "any file passes as a font" internal/settings/font.go \
  's.replace(`return "", false`, `return "woff2", true`)' $app -run '^(TestAdministratorImportsReplacesAndRemovesAFont)$'
mutate "font changes are not audited" internal/settings/font.go \
  's.replace(`c.Event("settings.font_changed"`, `c.Event("settings.updated"`)' $app -run '^(TestAdministratorImportsReplacesAndRemovesAFont)$'
mutate "a replaced font file stays on disk" internal/settings/font.go \
  's.replace("if found {", "if false && found {")' $app -run '^(TestAdministratorImportsReplacesAndRemovesAFont)$'
mutate "publishing skips the check" internal/pages/versions.go \
  's.replace("if err := s.perms.RequirePage(ctx, tx, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tp, err := lockPage(ctx, tx, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\thead, err := headVersion(ctx, tx, p)", "p, err := lockPage(ctx, tx, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\thead, err := headVersion(ctx, tx, p)")' $app -run '^(TestADatabaseOnlyOpensForThoseWhoMaySeeIt|TestArchivedPagesAreReadOnlyAndLeaveEveryList|TestEditRestrictionDoesNotInherit|TestEveryObjectRouteIsProtected|TestScheduledPublishingStopsWhenTheRightsAreGone)$'
mutate "search ignores permissions" internal/search/words.go \
  's.replace("JOIN (SELECT v.page_id FROM perm_visible_pages(@user, @credential) v WHERE v.page_id = ANY(@ids)) v ON v.page_id = o.id", "")' $app -run TestAWrongRowOfTheSearchTableShowsNothing
# Since spec 080 the picking narrows by restrictions and spaces for speed only: the rule in
# pickedRows is asked about every picked row, the total included. So these take away both.
mutate "a hidden page counts in a search" internal/search/words.go \
  's.replace("const notHidden = ` AND w.page_id NOT IN (SELECT unnest(@hidden::uuid[]))`", "const notHidden = ``").replace("JOIN (SELECT v.page_id FROM perm_visible_pages(@user, @credential) v WHERE v.page_id = ANY(@ids)) v ON v.page_id = o.id", "")' $app -run TestARestrictionCountsAtOnceInSearch
mutate "a space nobody gave counts in a search" internal/search/words.go \
  's.replace("FROM perm_spaces(@user, \x27space.view\x27, @credential) g JOIN spaces s", "FROM (SELECT id AS space_id FROM spaces) g JOIN spaces s").replace("JOIN (SELECT v.page_id FROM perm_visible_pages(@user, @credential) v WHERE v.page_id = ANY(@ids)) v ON v.page_id = o.id", "")' $app -run TestLosingASpaceCountsAtOnceInSearch
mutate "the search table misses the archive" internal/db/migrations/0028_search_pages.sql \
  's.replace("published = EXCLUDED.published, archived = EXCLUDED.archived,", "published = EXCLUDED.published,")' $app -run TestTheSearchTableFollowsThePage
mutate "the search table misses the trash" internal/db/migrations/0028_search_pages.sql \
  's.replace("published = EXCLUDED.published, archived = EXCLUDED.archived,", "archived = EXCLUDED.archived,")' $app -run TestTheSearchTableFollowsThePage
mutate "a hidden child shows as a branch" internal/pages/branches.go \
  's.replace("EXISTS (SELECT 1 FROM pages c WHERE c.parent_id = p.id AND ` + listed(\"c\") + `)", "EXISTS (SELECT 1 FROM pages c WHERE c.parent_id = p.id)")' $app -run TestAHiddenChildLeavesNoTraceInTheTree
mutate "the tree picks hidden rows and the rule has to stop them" internal/pages/branches.go \
  's.replace("AND ` + alias + `.id NOT IN (SELECT unnest(@hidden::uuid[]))`", "AND @hidden::uuid[] IS NOT NULL`")' $app -run TestAHiddenChildLeavesNoTraceInTheTree
mutate "the rows of a tree skip the rule" internal/pages/branches.go \
  's.replace("JOIN (SELECT v.page_id FROM perm_listed_pages(@user, @spaces) v WHERE v.page_id = ANY(@ids)) v ON v.page_id = p.id", "JOIN (SELECT unnest(@ids::uuid[]) AS page_id) v ON v.page_id = p.id")' $app -run TestAHiddenChildLeavesNoTraceInTheTree
mutate "export ignores permissions" internal/pages/export.go \
  's.replace("JOIN perm_visible_pages($1, $4) vis ON vis.page_id = p.id\n", "JOIN (SELECT id AS page_id FROM pages, (SELECT $1::uuid, $4::uuid[]) x) vis ON vis.page_id = p.id\n")' $app -run '^(TestExportLeavesOutWhatThePersonCannotSee|TestRestrictionsAcrossTreeSearchFavouritesAndExport)$'
mutate "moves can drop restrictions" internal/pages/tree.go \
  's.replace("if !slices.Contains(after, r) {", "if !slices.Contains(after, r) && len(before) < 0 {")' $app -run '^(TestMoveCannotQuietlyDropARestriction)$'
mutate "moves can create loops" internal/pages/tree.go \
  's.replace("if slices.Contains(tree, *parent) {", "if slices.Contains(tree, *parent) && len(tree) < 0 {")' $app -run '^(TestTreeMoveAndStableURL)$'
mutate "a page returns while its parent is in the trash" internal/pages/tree.go \
  's.replace("if parent.Status == StatusTrashed {", "if parent.Status == StatusTrashed && len(parent.Title) < 0 {")' $app -run '^(TestDeleteRestoreAndPurge|TestTrashCanBeSearchedAndWorkedOffTogether)$'
mutate "SVG shown inline" internal/attachments/attachments.go \
  's.replace(`"image/webp": true}`, `"image/webp": true, "text/xml; charset=utf-8": true, "text/plain": true, "text/xml": true}`)' $app -run '^(TestAttachmentsNeverTrustAFile|TestPageLookIsCheckedAndAudited)$'
mutate "publish loses its audit event" internal/pages/pages.go \
  's.replace("if err := record(ctx, tx, c, \"page.created\", p, map[string]any{\"parent_id\": in.parent, \"kind\": in.kind}); err != nil {", "if err := error(nil); err != nil {")' ./internal/app/ -run TestAuditAndOutboxPerStateChange
mutate "javascript links accepted" internal/document/document.go \
  's.replace("default:\n\t\treturn \"\", bad\n\t}\n\treturn href, nil", "default:\n\t}\n\treturn href, nil")' ./internal/document/
mutate "a file may point anywhere" internal/document/attrs.go \
  's.replace("return errors.New(\"files must point to an attachment\")", "id = \"\"")' ./internal/document/
mutate "free colours accepted" internal/document/attrs.go \
  's.replace("if !allowed[color] {", "if color == \"\" {")' ./internal/document/
mutate "any date accepted" internal/document/attrs.go \
  's.replace("if _, err := time.Parse(time.DateOnly, value); err != nil {", "if _, err := time.Parse(time.DateOnly, \"2026-01-01\"); err != nil {")' ./internal/document/
mutate "any number of columns accepted" internal/document/document.go \
  's.replace("if n.Type == TypeColumns && (len(n.Content) < minColumns || len(n.Content) > maxColumns) {", "if n.Type == TypeColumns && len(n.Content) < 0 {")' ./internal/document/
mutate "a table takes any width" internal/document/attrs.go \
  's.replace("if stretch, ok := intAttr(in[\"stretch\"]); ok && stretch >= 1 && stretch <= maxTableStretch {", "if stretch, ok := intAttr(in[\"stretch\"]); ok && stretch != maxTableStretch-99 {")' ./internal/document/
mutate "unknown panels accepted" internal/document/attrs.go \
  's.replace("panelKinds.keep(in, out, \"kind\")\n\tif out[\"kind\"] == nil {", "out[\"kind\"] = in[\"kind\"]\n\tif out[\"kind\"] == nil {")' ./internal/document/

mutate "a TOTP code can be replayed" internal/identity/factors.go \
  's.replace("WHERE user_id = $1 AND last_step < $2", "WHERE user_id = $1 AND last_step <= $2 + 100")' $app -run 'TestTOTP|TestAnAuthenticatorSetUpBeforeTheChangeOfLibraryStillLogsIn'
mutate "a TOTP code two steps away is accepted" internal/identity/factors.go \
  's.replace("range []int64{0, -1, 1} {", "range []int64{0, -1, 1, -2, 2} {")' ./internal/identity/ -run TestACodeTwoStepsAwayIsRefused
mutate "a TOTP code of the step before is refused" internal/identity/factors.go \
  's.replace("range []int64{0, -1, 1} {", "range []int64{0, 1} {")' ./internal/identity/ -run TestACodeFromOneStepEitherSideIsAccepted
mutate "a TOTP code counts under the wrong step" internal/identity/factors.go \
  's.replace("\t\t\treturn step, nil", "\t\t\treturn now, nil")' ./internal/identity/ -run TestACodeFromOneStepEitherSideIsAccepted
mutate "a TOTP code has eight digits" internal/identity/totp.go \
  's.replace("totpDigits = 6", "totpDigits = 8")' ./internal/identity/ -run TestACodeMatchesTheTestVectorsOfRFC6238
mutate "a new TOTP seed holds 80 bits" internal/identity/totp.go \
  's.replace("totpSeedBytes = 20", "totpSeedBytes = 10")' ./internal/identity/ -run TestANewKeyHolds160RandomBits
mutate "the enrolment address drops the period" internal/identity/totp.go \
  's.replace("\"&period=30&secret=\"", "\"&secret=\"")' ./internal/identity/ -run TestTheEnrolmentAddress
mutate "the QR code holds another address" internal/identity/totp.go \
  's.replace("qr.Encode(address, qr.M, qr.Auto)", "qr.Encode(address+\"&x\", qr.M, qr.Auto)")' ./internal/identity/ -run TestTheQRCodeHoldsTheEnrolmentAddress
mutate "password alone opens a session with TOTP on" internal/identity/identity.go \
  's.replace("mfa := len(methods) > 0", "mfa := false")' $app -run TestTOTP
mutate "OIDC takes over a local account by e-mail" internal/sso/sso.go \
  's.replace("if source != identity.SourceSCIM || hasPassword || !verified {", "if len(source) < 0 && hasPassword && verified {")' $app -run TestOIDCRefusals
mutate "OIDC ignores the nonce" internal/sso/sso.go \
  's.replace("if idToken.Nonce != f.Nonce {", "if len(idToken.Nonce) < 0 {")' $app -run TestOIDCRefusals
mutate "OIDC login is not tied to the browser" internal/sso/sso.go \
  's.replace("if binding == \"\" || binding != f.Binding {", "if len(binding) < 0 {")' $app -run TestOIDCRefusals
mutate "SCIM accepts a revoked token" internal/scim/scim.go \
  's.replace("WHERE token_hash = $1 AND revoked_at IS NULL", "WHERE token_hash = $1")' $app -run TestSCIMTokens
mutate "people can edit a group the provider owns" internal/identity/groups.go \
  's.replace("if c.System == \"\" && g.Source != SourceLocal {", "if len(g.Source) < 0 {")' $app -run TestSCIMEntra
mutate "deleting a group lifts restrictions" internal/identity/groups.go \
  's.replace("if _, err := tx.Exec(ctx, \"DELETE FROM groups WHERE id = $1\", id); err != nil {", "if _, err := tx.Exec(ctx, \"DELETE FROM page_restrictions WHERE subject_id = $1\", id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif _, err := tx.Exec(ctx, \"DELETE FROM groups WHERE id = $1\", id); err != nil {")' $app -run TestGroups
mutate "the app role can change audit events" internal/db/db.go \
  's.replace("\"REVOKE UPDATE, DELETE, TRUNCATE ON audit_events FROM \" + ident,", "")' $app -run TestApplicationRole
mutate "contract migrations ignore older nodes" internal/app/ops.go \
  's.replace("if oldest < pending[len(pending)-1].Version {", "if oldest < 0 {")' $app -run TestContract
mutate "disabled users keep their sessions" internal/identity/users.go \
  's.replace("\tif _, err := tx.Exec(ctx, \"DELETE FROM sessions WHERE user_id = $1\", id); err != nil {\n\t\treturn err\n\t}\n\t_, err := tx.Exec(ctx, \"DELETE FROM tool_accounts", "\t_, err := tx.Exec(ctx, \"DELETE FROM tool_accounts")' $app -run TestAdminUserManagement

mutate "links reveal hidden pages" internal/pages/details.go \
  's.replace("return `JOIN perm_listed_pages($1, ` + spaces + `) v ON v.page_id = p.id", "return `JOIN (SELECT $1::uuid AS u, ` + spaces + `::uuid[] AS c) v ON true")' $app -run TestDetailsNeverRevealHiddenPages
mutate "a header can be a file from another page" internal/attachments/attachments.go \
  's.replace("WHERE a.id = $1 AND a.page_id = $2 AND a.status = \x27active\x27`, id, pageID)", "WHERE a.id = $1 AND $2::uuid IS NOT NULL AND a.status = \x27active\x27`, id, pageID)")' $app -run TestPageLook
mutate "anyone can undo a delete" internal/trash/trash.go \
  's.replace("AND deleted_by = $2", "AND $2::uuid IS NOT NULL")' $app -run TestUndoOfADelete
mutate "undo never runs out" internal/trash/trash.go \
  's.replace("AND deleted_at > now() - make_interval(secs => $3) FOR UPDATE", "AND $3::float8 > 0 FOR UPDATE")' $app -run TestUndoOfADelete
mutate "any theme is accepted" internal/identity/preferences.go \
  's.replace("case !slices.Contains(themes, p.Theme):", "case len(p.Theme) < 0:")' $app -run TestPreferences
mutate "any name is an entry of the sidebar" internal/identity/preferences.go \
  's.replace("if seen[name] || !slices.Contains(known, name) {", "if seen[name] || len(known) < 0 {")' $app -run TestOwnSidebar
mutate "an entry of the sidebar may be named twice" internal/identity/preferences.go \
  's.replace("if seen[name] || !slices.Contains(known, name) {", "if !slices.Contains(known, name) {")' $app -run TestOwnSidebar
mutate "a shortcut may go anywhere" internal/spaces/shortcuts.go \
  's.replace("if err != nil || strings.HasPrefix(lower", "if (err != nil && len(lower) < 0) || strings.HasPrefix(lower")' $app -run TestShortcuts
mutate "the directory counts hidden pages" internal/spaces/directory.go \
  's.replace("FROM pages p JOIN perm_listed_pages($1, $8) v ON v.page_id = p.id", "FROM pages p")' $app -run TestDirectory
mutate "quick search shows people to everyone" internal/identity/users.go \
  's.replace("WHERE perm_has_global($3, $4)", "WHERE $3::uuid IS NOT NULL AND $4::text IS NOT NULL")' $app -run TestQuickSearch
mutate "quick search shows hidden files" internal/attachments/attachments.go \
  's.replace("SELECT v.page_id FROM perm_listed_pages($1, ` + spaces + `) v", "SELECT v.page_id FROM (SELECT p.id AS page_id, ` + spaces + `::uuid[] AS c FROM pages p) v")' $app -run TestQuickSearch
mutate "a row menu counts as a visit" internal/pages/details.go \
  's.replace("out.Can, err = s.capabilities(ctx, c, p)\n\treturn out, err", "s.touchRecent(ctx, c.UserID, p)\n\tout.Can, err = s.capabilities(ctx, c, p)\n\treturn out, err")' $app -run TestOpeningARowMenu

mutate "archived pages stay writable" internal/permissions/evaluate.go \
  's.replace("if p.Archived && !worksOnArchivedPage(in.Action) {", "if p.Archived && len(in.Action) < 0 {")' $perms
mutate "templates open as pages" internal/permissions/evaluate.go \
  's.replace("p.Kind != KindTemplate, true)", "true, true)")' $perms
mutate "SQL: lists show archived pages" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND p.archived_at IS NULL\n      AND p.id NOT IN (SELECT h.page_id", "      AND true\n      AND p.id NOT IN (SELECT h.page_id")' $perms
mutate "SQL: templates show in lists" internal/db/migrations/0078_credential_limits.sql \
  's.replace("AND p.kind <> \x27template\x27\n", "\n")' $perms
mutate "a label reveals hidden pages" internal/pages/labels.go \
  's.replace("JOIN perm_listed_pages($1, $6) v ON v.page_id = l.page_id", "JOIN (SELECT $1::uuid AS u, $6::uuid[] AS c) v ON true")' $app -run TestLabelsAreCleanedAndNeverRevealHiddenPages
mutate "a spelling suggestion uses hidden titles" internal/search/search.go \
  's.replace("AND w.page_id NOT IN (SELECT h.page_id FROM perm_hidden_pages($1) h)", "")' $app -run TestSearchFiltersNeverRevealHiddenPages
mutate "a move skips hidden pages" internal/pages/move.go \
  's.replace("if hidden {\n", "if hidden && len(tree) < 0 {\n")' $app -run TestMoveBetweenSpacesIsRefusedWhenItWouldTouchTooMuch
mutate "a restore drops a restriction" internal/pages/archive.go \
  's.replace("if len(parents) > 0 && !withParents {", "if len(parents) < 0 && !withParents {")' $app -run TestARestoreBelowAnArchivedPageCannotDropARestriction
mutate "publishing ignores required approval" internal/pages/control.go \
  's.replace("\treturn s.requireApproved(ctx, tx, p, title, doc)\n", "\treturn nil\n")' $app -run TestASpaceCanRequireApprovalOfTheExactText
mutate "a scheduled publish ignores lost rights" internal/pages/schedule.go \
  's.replace("made, err = s.Publish(ctx, identity.Caller{UserID: due.user}, due.page,", "var author uuid.UUID\n\t\t_ = s.pool.QueryRow(ctx, \"SELECT created_by FROM pages WHERE id = $1\", due.page).Scan(&author)\n\t\tmade, err = s.Publish(ctx, identity.Caller{UserID: author}, due.page,")' $app -run TestScheduledPublishingStopsWhenTheRightsAreGone
# Wave DV2 (spec 106, D7 to D12): a scheduled publish, and who a version names.
mutate "a publish replaces a newer version unasked" internal/pages/versions.go \
  's.replace("if head != in.BaseVersion \x26\x26 !in.Overwrite {", "if false \x26\x26 head != in.BaseVersion \x26\x26 !in.Overwrite {")' $app -run '^(TestVersionsConflictRestoreCompare|TestAVersionMadeAnotherWayIsNeverPublishedOverUnasked|TestAScheduledPublishNeverReplacesAVersionMadeSince)$'
mutate "a scheduled publish replaces a version made since" internal/pages/schedule.go \
  's.replace("BaseVersion: text.base, Silent: due.silent})", "BaseVersion: text.base, Overwrite: true, Silent: due.silent})")' $app -run '^(TestAScheduledPublishNeverReplacesAVersionMadeSince|TestAScheduledSharedDraftBehindTheHeadIsNotPublished)$'
mutate "a scheduled publish ignores the shared draft" internal/pages/schedule.go \
  's.replace("\t\tif ok {\n\t\t\treturn sharedText(p, shared)", "\t\tif ok \x26\x26 false {\n\t\t\treturn sharedText(p, shared)")' $app -run '^(TestAScheduledPublishWithTheServicePublishesTheSharedDraft|TestAScheduledSharedDraftWhoseTextIsUnknownIsNotPublished)$'
mutate "a scheduled publish of the shared draft names nobody who typed it" internal/pages/schedule.go \
  's.replace("\t\tif text.shared {\n", "\t\tif text.shared \x26\x26 false {\n")' $app -run '^TestAScheduledPublishWithTheServicePublishesTheSharedDraft$'
mutate "a failed scheduled publish tells nobody" internal/notify/fanout.go \
  's.replace("\t\t\"page.schedule_failed\":  s.onScheduleFailed,\n", "")' $app -run '^TestAScheduledPublishNeverReplacesAVersionMadeSince$'
mutate "a schedule ended by someone else's publish is not told" internal/pages/schedule.go \
  's.replace("|| (err == nil \x26\x26 scheduledBy == c.UserID)", "|| err == nil")' $app -run '^TestAScheduleEndedBySomeoneElsesPublishIsTold$'
mutate "a shared draft keeps a noted value that is not a version" internal/collab/collab.go \
  's.replace(" || v < 0 || v > math.MaxInt32 || v != math.Trunc(v) {", " || math.IsNaN(v) {")' $app -run '^TestASharedDraftNotesOnlyAVersionNumber$'
mutate "every publish names the people of the shared draft" internal/httpapi/handlers_content.go \
  's.replace("if in.SharedDraft \x26\x26 !PrincipalFrom(r.Context()).ViaToken {", "if true {")' $app -run '^TestOnlyAPublishOfTheSharedDraftNamesItsAuthors$'
mutate "a token's publish names the people of the shared draft" internal/httpapi/handlers_content.go \
  's.replace("if in.SharedDraft \x26\x26 !PrincipalFrom(r.Context()).ViaToken {", "if in.SharedDraft {")' $app -run '^TestOnlyAPublishOfTheSharedDraftNamesItsAuthors$'
mutate "handing over gives delete own" internal/permissions/service.go \
  's.replace("SELECT p.space_id, p.status, p.created_by, p.kind,", "SELECT p.space_id, p.status, COALESCE(p.owner_id, p.created_by), p.kind,")' $app -run TestHandingOverAPageGivesNoRightToDeleteIt
mutate "a bulk job skips the check" internal/pages/content.go \
  's.replace("if err := s.applyContent(ctx, c, id, in.Action); err != nil {", "var author uuid.UUID\n\t\t_ = s.pool.QueryRow(ctx, \"SELECT created_by FROM pages WHERE id = $1\", id).Scan(&author)\n\t\t_ = c\n\t\tif err := s.applyContent(ctx, identity.Caller{UserID: author}, id, in.Action); err != nil {")' $app -run TestContentScreenFiltersAndReportsWhatWorked

mutate "the trash names a hidden page" internal/trash/trash.go \
  's.replace("CASE WHEN h.page_id IS NULL THEN t.title ELSE \x27\x27 END, t.deleted_by", "t.title, t.deleted_by")' $app -run TestTrashNeverNamesWhatIsHiddenFromThePerson
mutate "the trash search finds a hidden title" internal/trash/trash.go \
  's.replace("($2 = \x27\x27 OR (h.page_id IS NULL AND position(", "($2 = \x27\x27 OR (position(")' $app -run TestTrashNeverNamesWhatIsHiddenFromThePerson
mutate "a hidden item can be purged by hand" internal/trash/trash.go \
  's.replace("if hidden {\n", "if hidden && len(it.Title) < 0 {\n")' $app -run TestTrashNeverNamesWhatIsHiddenFromThePerson
mutate "a purge takes hidden pages along" internal/trash/trash.go \
  's.replace("OR h.page_id IN (SELECT t.descendant_id FROM page_tree t WHERE t.ancestor_id = $2))", "OR h.page_id = $2)")' $app -run TestPurgingAPageIsRefusedWhenAPageBelowItIsHidden
mutate "a copy can lose a restriction from above" internal/pages/tree.go \
  's.replace("lost, _, err := inheritedChange(ctx, tx, p, in.ParentID)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif len(lost) > 0 {", "lost, _, err := inheritedChange(ctx, tx, p, in.ParentID)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif len(lost) < 0 {")' $app -run TestACopyCannotQuietlyLoseAnInheritedRestriction
mutate "any file comes through a template" internal/attachments/attachments.go \
  's.replace("if !slices.Contains(pageIDs, a.PageID) {", "if !slices.Contains(pageIDs, a.PageID) && len(a.Filename) < 0 {")' $app -run TestTemplateFilesFollowTheRuleOfTheTemplate
mutate "template files ignore who may read the template" internal/templates/templates.go \
  's.replace("if err := s.requireSeen(ctx, c, t); err != nil {\n\t\treturn attachments.Attachment{}, nil, err\n\t}\n\tpageIDs, err", "pageIDs, err")' $app -run TestTemplateFilesFollowTheRuleOfTheTemplate
# Guided templates (spec 074, wave GT1): a set is whole or not made at all.
mutate "a set is committed page by page instead of once" internal/templates/sets.go \
  's.replace("made, skipped, err := s.pages.AddSetPage(ctx, tx, c, pages.SetPage{", "made, skipped, err := func() (pages.Page, []string, error) { var made pages.Page; var skipped []string; err := pgx.BeginFunc(ctx, s.pool, func(own pgx.Tx) error { var err error; made, skipped, err = s.pages.AddSetPage(ctx, own, c, pages.SetPage{").replace("Before: func(name string) error { return step(ctx, hooks, name, i) }})", "Before: func(name string) error { return step(ctx, hooks, name, i) }}); return err }); return made, skipped, err }()")' $app -run TestAFailureAtAnyStepOfASetLeavesNoTrace
mutate "an entry the creator may not make is let through instead of refusing the set" internal/templates/sets.go \
  's.replace("if len(missingRights) > 0 {", "if len(missingRights) < 0 {")' $app -run 'TestASetIsRefusedWholeWhenTheCreatorLacksARightOnPartOfIt|TestAWorkflowEntryNeedsTheRightToChooseOne'
mutate "a restricted entry is made without its restriction" internal/templates/sets.go \
  's.replace("if !e.Restrictions.any() {\n\t\treturn nil\n\t}\n\tif err := before()", "if true {\n\t\treturn nil\n\t}\n\tif err := before()")' $app -run 'TestASetIsRefusedWholeWhenTheCreatorLacksARightOnPartOfIt|TestAFailureAtAnyStepOfASetLeavesNoTrace'
mutate "a value of a template reaches a reader" internal/document/template.go \
  's.replace("if HasTemplateValues(n) {", "if HasTemplateValues(n) && len(n.Type) < 0 {")' ./internal/document/
mutate "a link of a set points to the wrong page" internal/templates/sets.go \
  's.replace("if id, ok := pageOf[key]; ok {\n\t\t\treturn link(id), true", "if _, ok := pageOf[key]; ok {\n\t\t\treturn link(pageOf[RootKey]), true")' $app -run TestLinksBetweenEntriesResolveInOnePass
mutate "a request sent twice makes two sets" internal/templates/sets.go \
  's.replace("if p.key != \"\" {", "if p.key == \"never\" {")' $app -run TestADoubleSubmitMakesOneSet
mutate "a guided template is offered while its part is off" internal/templates/templates.go \
  's.replace("AND (NOT ` + guidedOf + ` OR $3)", "AND (true OR $3)")' $app -run TestEveryRouteOfGuidedTemplatesIsOffWhileThePartIsOff
mutate "a guided template is used while its part is off" internal/templates/sets.go \
  's.replace("if !p.version.Manifest.usesGuidedParts(p.texts) && !p.t.Guided {", "if true {")' $app -run TestEveryRouteOfGuidedTemplatesIsOffWhileThePartIsOff
mutate "a set is made in another space than its template's" internal/templates/sets.go \
  's.replace("if t.Hidden || (t.SpaceID != nil && *t.SpaceID != in.SpaceID) {", "if t.Hidden {")' $app -run TestMissingPlacesRefuseTheSetAndKeepNothing
mutate "a template takes a 101st page" internal/templates/manifest.go \
  's.replace("if len(m.Entries) > maxEntries {", "if len(m.Entries) > maxEntries+1 {")' ./internal/templates/
mutate "a template goes a 7th level deep" internal/templates/manifest.go \
  's.replace("if level > maxLevels {", "if level > maxLevels+1 {")' ./internal/templates/
mutate "a template asks a 41st question" internal/templates/manifest.go \
  's.replace("if len(names) > maxSetFields {", "if len(names) > maxSetFields+1 {")' ./internal/templates/
mutate "a link to an entry that is not there is kept" internal/templates/manifest.go \
  's.replace("if _, _, found := m.entry(key); !found {", "if _, _, found := m.entry(key); found && !found {")' ./internal/templates/
mutate "a background set keeps its answers after it ends" internal/templates/setjob.go \
  's.replace("if ctx.Err() == nil {", "if ctx.Err() != nil {")' $app -run TestABackgroundSetKilledHalfwayLeavesNothingAndCompletesOnRetry
mutate "a second background set of one person runs at once" internal/templates/setjob.go \
  's.replace("if !mine {", "if !mine && mine {")' $app -run TestBackgroundSetsTakeTurnsPerPersonAndPerSpace
mutate "the empty page of someone else makes way for a set" internal/templates/sets.go \
  's.replace("if err := s.pages.TrashEmptyPage(ctx, tx, c, *p.replaces); err != nil {", "if err := s.pages.TrashEmptyPage(ctx, tx, c, *p.replaces); err != nil && err == nil {")' $app -run TestTheEmptyPageMakesWayInTheSameTransaction
mutate "a plain template changed by the previous release keeps its old version" internal/templates/versions.go \
  's.replace("m.Entries = slices.Clone(m.Entries)", "m.Entries = m.Entries[:len(m.Entries):len(m.Entries)]")' $app -run TestAPlainTemplateSavedByTheOlderReleaseGetsItsNextVersionOnFirstUse
# Guided templates (spec 074, wave GT2): the server checks every answer, whatever the browser said.
fields=./internal/templates/fields/
mutate "a required question is not checked on the server" internal/templates/fields/answer.go \
  's.replace("if s.Required && s.Kind != KindYesNo {", "if false && s.Required && s.Kind != KindYesNo {")' $fields
mutate "a number over its highest is let through" internal/templates/fields/answer.go \
  's.replace("if s.Max != nil && n > *s.Max {", "if false && s.Max != nil && n > *s.Max {")' $fields
mutate "a number under its lowest is let through" internal/templates/fields/answer.go \
  's.replace("if s.Min != nil && n < *s.Min {", "if false && s.Min != nil && n < *s.Min {")' $fields
mutate "a date before its earliest day is let through" internal/templates/fields/answer.go \
  's.replace("ok && value < earliest {", "ok && false && value < earliest {")' $fields
mutate "a date after its latest day is let through" internal/templates/fields/answer.go \
  's.replace("ok && value > latest {", "ok && false && value > latest {")' $fields
mutate "a link of another scheme is let through" internal/templates/fields/answer.go \
  's.replace("(!strings.EqualFold(u.Scheme, \"https\") && !strings.EqualFold(u.Scheme, \"http\"))", "false")' $fields
mutate "a choice that is not an option is let through" internal/templates/fields/answer.go \
  's.replace("\t\tif !slices.Contains(s.Options, value) {", "\t\tif false {")' $fields
mutate "a default that is no answer is saved" internal/templates/fields/spec.go \
  's.replace("\tif _, p := Answer(loose, s.DefaultValue(today, \"\"), today); p != nil {", "\tif _, p := Answer(loose, s.DefaultValue(today, \"\"), today); p != nil && false {")' $fields
mutate "a required yes/no field is saved" internal/templates/fields/spec.go \
  's.replace("\tcase s.Kind == KindYesNo && s.Required:", "\tcase s.Kind == KindYesNo && s.Required && false:")' $fields
mutate "a page field accepts a page the creator cannot see" internal/templates/answers.go \
  's.replace("\t\tif apperr.IsNotFound(err) {", "\t\tif apperr.IsNotFound(err) {\n\t\t\terr = nil\n\t\t}\n\t\tif false {")' $app -run TestPagesAndPeopleAreCheckedAgainstWhatTheCreatorMaySee
mutate "a person the creator cannot see is chosen" internal/templates/answers.go \
  's.replace("\t\tif !visible {", "\t\tif !visible && false {")' $app -run TestPagesAndPeopleAreCheckedAgainstWhatTheCreatorMaySee
mutate "a person who is no longer active is chosen" internal/templates/answers.go \
  's.replace("\t\tif len(gone) > 0 {", "\t\tif len(gone) < 0 {")' $app -run TestPagesAndPeopleAreCheckedAgainstWhatTheCreatorMaySee
mutate "a label off the fixed list of the space is taken" internal/templates/answers.go \
  's.replace("refused, err := labels.Refused(ctx, s.pool, p.spaceID, value)", "refused, err := labels.Refused(ctx, s.pool, p.spaceID, value)\n\t\trefused = false")' $app -run TestALabelFieldFollowsTheFixedListOfTheSpace
mutate "the settings of a question are saved without their check" internal/templates/form.go \
  's.replace("\tif len(problems) > 0 {", "\tif len(problems) < 0 {")' $app -run TestTheSettingsOfAQuestionAreCheckedBeforeTheyAreSaved
mutate "saving plain questions turns a template guided" internal/templates/form.go \
  's.replace("\t\t\tif string(a) == string(b) {", "\t\t\tif string(a) == string(b) && false {")' $app -run TestSavingPlainQuestionsKeepsATemplatePlain
mutate "a form bound to an older version gets the newest" internal/templates/offer.go \
  's.replace("\tif number > 0 {", "\tif number > 0 && false {")' $app -run TestAFormBoundToAnOlderVersionMakesThatVersion
mutate "the dry run checks other answers than the real run" internal/templates/sets.go \
  's.replace("func (s *Service) CheckSet(ctx context.Context, c identity.Caller, id uuid.UUID, in SetInput) (SetCheck, error) {", "func (s *Service) CheckSet(ctx context.Context, c identity.Caller, id uuid.UUID, in SetInput) (SetCheck, error) {\n\tdelete(in.Answers, \"Size\")")' $app -run TestTheDryRunAndTheRealRunAgree
mutate "the real run titles its pages otherwise than the dry run" internal/templates/sets.go \
  's.replace("Title: pp.Title,", "Title: strings.ToUpper(pp.Title),")' $app -run TestTheDryRunAndTheRealRunAgree
# Suggest mode in the browser (spec 105, wave SG3): every own edit becomes a proposal while it is
# on, what comes from elsewhere is left alone, the limit holds, own proposals are withdrawn, words
# typed in another's proposal are not part of it, and a new shared draft is filled outside Undo.
mutate_web "an edit in suggest mode is applied directly" src/components/editor/suggest-mode.ts \
  's.replace("if (!this.storage.on) {", "if (true) {")' src/components/editor/suggest-mode.test.ts
mutate_web "typing that the shared document brings is rewritten" src/components/editor/suggest-mode.ts \
  's.replace("!tr.getMeta(ySyncPluginKey) \x26\x26", "")' src/components/editor/suggest-mode.test.ts
mutate_web "a page takes more than 500 open proposals" src/components/editor/suggest-mode.ts \
  's.replace("countProposals(result.tr.doc) > OPEN_LIMIT", "countProposals(result.tr.doc) > OPEN_LIMIT + 1")' src/components/editor/suggest-mode.test.ts
mutate_web "words typed inside another person's proposal take its mark" src/components/editor/suggest-mode.ts \
  's.replace("next(withoutInherited(state, transaction));", "next(transaction);")' src/components/editor/suggest-mode.test.ts
mutate_web "rejecting one's own proposal is reported as a rejection" src/components/editor/proposal-facts.ts \
  's.replace("withdraw: ids(found.filter((p) => p.by === me)),", "withdraw: [],")' src/components/editor/proposal-facts.test.ts
mutate_web "a new shared draft is filled inside Undo" src/components/editor/together.tsx \
  's.replace(".setMeta(\x27addToHistory\x27, false)", "")' src/components/editor/shared-base.test.ts
mutate_web "one's own new paragraph turned into a heading loses its proposal" src/components/editor/suggest.ts \
  's.replace("if (asPart) return asPart;", "")' src/components/editor/suggest.test.ts
mutate_web "what the editor adds after one's own edit stays unmarked" src/components/editor/suggest-mode.ts \
  's.replace("return tr.setMeta(SUGGEST_SKIP, true);", "return null;")' src/components/editor/suggest-mode.test.ts
mutate_web "what the editor adds after another's edit is marked as well" src/components/editor/suggest-mode.ts \
  's.replace("!isOwnEdit(root) ||", "")' src/components/editor/suggest-mode.test.ts
mutate_web "History folds into More before Suggest changes does" src/components/editor/tool-fold.ts \
  's.replace("\x27suggest\x27,\n  \x27history\x27,", "\x27history\x27,\n  \x27suggest\x27,")' src/components/editor/toolbar.test.ts
mutate_web "the form lets a number over its highest through" src/template-fields.ts \
  's.replace("if (s.max !== undefined && parsed.n > s.max)", "if (false)")' src/template-fields.test.ts
mutate_web "the form lets a link of any scheme through" src/template-fields.ts \
  's.replace("if ((u.protocol !== \x27https:\x27 && u.protocol !== \x27http:\x27) || u.host === \x27\x27)", "if (u.host === \x27\x27)")' src/template-fields.test.ts
# Guided templates (spec 074, wave GT3): conditions, decided by the server, again on submit.
conds=./internal/conditions/
mutate "a condition: below takes the bound itself" internal/conditions/conditions.go \
  's.replace("\tcase OpLt:\n\t\treturn a < b", "\tcase OpLt:\n\t\treturn a <= b")' $conds
mutate "a condition: at most refuses the bound itself" internal/conditions/conditions.go \
  's.replace("\tcase OpLe:\n\t\treturn a <= b", "\tcase OpLe:\n\t\treturn a < b")' $conds
mutate "a condition: above takes the bound itself" internal/conditions/conditions.go \
  's.replace("\tcase OpGt:\n\t\treturn a > b", "\tcase OpGt:\n\t\treturn a >= b")' $conds
mutate "a condition: at least refuses the bound itself" internal/conditions/conditions.go \
  's.replace("\tcase OpGe:\n\t\treturn a >= b", "\tcase OpGe:\n\t\treturn a > b")' $conds
mutate "a condition: equals is the wrong way round" internal/conditions/conditions.go \
  's.replace("\tcase OpEq:\n\t\treturn a == b", "\tcase OpEq:\n\t\treturn a != b")' $conds
mutate "a condition: before takes the same day" internal/conditions/conditions.go \
  's.replace("\t\treturn answer < day", "\t\treturn answer <= day")' $conds
mutate "a condition: on or after refuses the same day" internal/conditions/conditions.go \
  's.replace("\t\treturn answer >= day", "\t\treturn answer > day")' $conds
mutate "a condition: contains tests only the start" internal/conditions/conditions.go \
  's.replace("return strings.Contains(a.lower, strings.ToLower(t.Value))", "return strings.HasPrefix(a.lower, strings.ToLower(t.Value))")' $conds
mutate "a condition: is minds capitals in words" internal/conditions/conditions.go \
  's.replace("return a.lower == strings.ToLower(t.Value)", "return a.value == t.Value")' $conds
mutate "a condition: is one of takes anything" internal/conditions/conditions.go \
  's.replace("\t\treturn listed(t.Values, value, steps)", "\t\treturn len(t.Values) > 0")' $conds
mutate "a condition: includes takes any choice" internal/conditions/conditions.go \
  's.replace("\t\t_, found := a.items[t.Value]", "\t\tfound := len(a.items) > 0")' $conds
mutate "a condition: includes all of takes some of them" internal/conditions/conditions.go \
  's.replace("if _, found := a.items[want]; !found {", "if _, found := a.items[want]; !found && false {")' $conds
mutate "a condition: an unanswered yes/no is not a no" internal/conditions/conditions.go \
  's.replace("\t\treturn value != \"yes\"", "\t\treturn value == \"no\"")' $conds
mutate "a condition: is a member of is the wrong way round" internal/conditions/conditions.go \
  's.replace("\tcase OpMember:\n\t\t\treturn member", "\tcase OpMember:\n\t\t\treturn !member")' $conds
mutate "a condition: a deleted group still decides" internal/conditions/conditions.go \
  's.replace("slices.Contains(f.MissingGroups, t.Value)", "len(f.MissingGroups) < 0")' $conds
mutate "a condition: an empty value is treated as not empty" internal/conditions/conditions.go \
  's.replace("\tempty := value == \"\"\n", "\tempty := value == \"\" && false\n")' $conds
mutate "a condition: is not on an empty value is false" internal/conditions/conditions.go \
  's.replace("\tcase OpIsNot, OpNe, OpExcludes:\n\t\tif empty {\n\t\t\treturn true", "\tcase OpIsNot, OpNe, OpExcludes:\n\t\tif empty {\n\t\t\treturn false")' $conds
mutate "a condition: all of holds when one test fails" internal/conditions/conditions.go \
  's.replace("\t\t\tif !test(i) {", "\t\t\tif !test(i) && false {")' $conds
mutate "a condition takes an eleventh test" internal/conditions/conditions.go \
  's.replace("\tif len(c.Tests) > MaxTests {\n\t\treturn &Problem{Code: \"too_many_tests\"", "\tif len(c.Tests) > MaxTests+1 {\n\t\treturn &Problem{Code: \"too_many_tests\"")' $conds
mutate "a condition tests a later question" internal/conditions/conditions.go \
  's.replace("\t\tif s.Later[t.Field] {", "\t\tif false {")' $conds
mutate "a condition takes an operator its kind lacks" internal/conditions/conditions.go \
  's.replace("\tif !slices.Contains(Operators[field.Kind], t.Op) {\n\t\treturn \"bad_op\"", "\tif false {\n\t\treturn \"bad_op\"")' $conds
mutate "a section a condition removes is kept" internal/document/conditional.go \
  's.replace("ok && holds(cond) {", "ok && (holds(cond) || true) {")' ./internal/document/
mutate "a section of a template reaches a reader" internal/document/template.go \
  's.replace("if HasConditionals(n) {", "if HasConditionals(n) && len(n.Type) < 0 {")' ./internal/document/
mutate "sections nest four deep" internal/document/conditional.go \
  's.replace("if depth > MaxConditionalDepth {", "if depth > MaxConditionalDepth+1 {")' ./internal/document/
mutate "an answer to a hidden question is kept" internal/templates/answers.go \
  's.replace("if !shown || !conditions.Holds(spec.Condition, facts) {", "if !shown {")' $app -run TestATamperedSubmitThatAnswersAHiddenFieldIsIgnored
mutate "the server trusts the browser on which questions were shown" internal/templates/answers.go \
  's.replace("if !shown || !conditions.Holds(spec.Condition, facts) {", "if _, sent := given[spec.Name]; !sent && (!shown || !conditions.Holds(spec.Condition, facts)) {")' $app -run TestATamperedSubmitThatAnswersAHiddenFieldIsIgnored
mutate "a hidden step still asks its questions" internal/templates/answers.go \
  's.replace("shown = step >= len(m.Steps) || conditions.Holds(m.Steps[step].Condition, facts)", "shown = true")' $app -run TestAHiddenStepDropsTheAnswersOfItsQuestions
mutate "an entry is made whatever its condition" internal/templates/sets.go \
  's.replace("(kept[e.Parent] && conditions.Holds(e.Condition, got.facts))", "kept[e.Parent]")' $app -run TestAnEntryLeftOutTakesItsChildrenAndItsLinksBecomeText
mutate "the pages below an entry left out are made" internal/templates/sets.go \
  's.replace("(kept[e.Parent] && conditions.Holds(e.Condition, got.facts))", "(true && conditions.Holds(e.Condition, got.facts))")' $app -run TestAnEntryLeftOutTakesItsChildrenAndItsLinksBecomeText
mutate "a link to an entry left out leaves nothing" internal/templates/sets.go \
  's.replace("\t\ttitle := titles[key]", "\t\ttitle := \"\"")' $app -run TestAnEntryLeftOutTakesItsChildrenAndItsLinksBecomeText
mutate "a file of a removed section is copied" internal/templates/sets.go \
  's.replace("planned.skipFiles = filesLeftOut(texts[e.Key], doc)", "planned.skipFiles = nil")' $app -run TestSectionsOfTextAreKeptOrRemovedWithTheirFiles
mutate "conditions are saved without their check" internal/templates/versions.go \
  's.replace("if err := s.checkConditions(ctx, tx, t, m, texts, use); err != nil {", "if err := s.checkConditions(ctx, tx, t, m, texts, use); err != nil \x26\x26 false {")' $app -run 'TestAConditionOnAQuestionThatNoLongerExistsIsRefusedAtSave|TestACycleOrASelfReferenceIsRefusedAtSave'
mutate "a deleted group is saved in a condition" internal/templates/rules.go \
  's.replace("for _, id := range gone {", "for _, id := range gone[:0] {")' $app -run TestTheValidatorHoldsAConditionToItsShape
mutate "the first page takes a condition" internal/templates/rules.go \
  's.replace("root.Condition != nil {", "root.Condition != nil && false {")' $app -run TestTheValidatorHoldsAConditionToItsShape
mutate "a label rule adds its label whatever its condition" internal/templates/rules.go \
  's.replace("if r.Entry != e.Key || !conditions.Holds(r.When, facts) {", "if r.Entry != e.Key {")' $app -run TestLabelRulesAddLabelsAndFollowTheFixedList
mutate "a rename leaves the conditions of questions behind" internal/templates/rules.go \
  's.replace("\t\tout[i].Condition = renamedCondition(out[i].Condition, from, to)\n\t}\n\treturn out\n}\n\nfunc renameInSteps", "\t}\n\treturn out\n}\n\nfunc renameInSteps")' $app -run TestARenameOfAQuestionIsCarriedIntoItsConditions
# Rights per template and approval (spec 074, wave GT4).
mutate "a users list is ignored" internal/templates/access.go \
  's.replace("st.useListed = len(st.rights.Use) == 0 || matches(c.UserID, user.Groups, st.rights.Use)", "st.useListed = true")' $app -run TestAUsersListOnlyNarrowsWhoMayUseATemplate
mutate "a users list grants what page.create would" internal/templates/sets.go \
  's.replace("if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, in.SpaceID, permissions.PageCreate); err != nil {", "if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, in.SpaceID, permissions.PageCreate); err != nil \x26\x26 len(st.rights.Use) == 0 {").replace("if err := s.perms.RequireSpace(ctx, tx, c.UserID, p.spaceID, permissions.PageCreate); err != nil {", "if err := s.perms.RequireSpace(ctx, tx, c.UserID, p.spaceID, permissions.PageCreate); err != nil \x26\x26 len(p.st.rights.Use) == 0 {")' $app -run TestAUsersListOnlyNarrowsWhoMayUseATemplate
mutate "an editors list grants what space.templates would" internal/templates/access.go \
  's.replace("return st.manager \x26\x26 (st.editListed || st.t.SpaceID == nil)", "return (st.manager || len(st.rights.Edit) > 0) \x26\x26 (st.editListed || st.t.SpaceID == nil)")' $app -run TestAnEditorsListOnlyNarrowsWhoOfTheManagersMayChangeATemplate
mutate "an editors list may leave out who sets it" internal/templates/rights.go \
  's.replace("if len(edit) > 0 \x26\x26 !matches(c.UserID, st.groups, edit) {", "if false {")' $app -run TestAnEditorsListOnlyNarrowsWhoOfTheManagersMayChangeATemplate
mutate "whoever runs the space sets the lists, not only clears them" internal/templates/rights.go \
  's.replace("return st.manages() || (clearing \x26\x26 st.administer)", "return st.manages() || ((clearing || true) \x26\x26 st.administer)")' $app -run TestAnEditorsListOnlyNarrowsWhoOfTheManagersMayChangeATemplate
mutate "an outsider is told forbidden instead of not found" internal/templates/access.go \
  's.replace("\t\treturn apperr.Forbidden()\n\t}\n\treturn apperr.NotFound()", "\t\treturn apperr.Forbidden()\n\t}\n\treturn apperr.Forbidden()")' $app -run TestAUsersListOnlyNarrowsWhoMayUseATemplate
mutate "an outsider learns a draft is not in use" internal/templates/sets.go \
  's.replace("if seen, seenErr := s.maySee(ctx, s.pool, st); seenErr != nil || !seen {", "if seen, seenErr := s.maySee(ctx, s.pool, st); seenErr != nil || (!seen \x26\x26 false) {")' $app -run TestAWaitingOrWithdrawnVersionNeverMakesPages
mutate "a template of all spaces goes past its chosen spaces" internal/templates/sets.go \
  's.replace("slices.Contains(st.rights.Spaces, spaceID)", "true")' $app -run TestATemplateOfAllSpacesIsOfferedOnlyInItsChosenSpaces
mutate "the gallery ignores the users list" internal/templates/templates.go \
  's.replace("AND (NOT EXISTS (SELECT 1 FROM template_rights r WHERE r.template_id = t.id AND r.kind = \x27use\x27)", "AND (true")' $app -run TestAUsersListOnlyNarrowsWhoMayUseATemplate
mutate "the gallery offers a draft to everyone" internal/templates/templates.go \
  's.replace("(COALESCE(t.owner_id, t.created_by) = $1 AND t.state IN", "(t.state IN")' $app -run TestAWaitingOrWithdrawnVersionNeverMakesPages
mutate "a waiting version is offered before approval" internal/templates/offer.go \
  's.replace("\tcase StateApproved:\n", "\tcase StateApproved, StateWaiting:\n")' $app -run TestAWaitingOrWithdrawnVersionNeverMakesPages
mutate "a withdrawn version makes pages" internal/templates/offer.go \
  's.replace("\tcase StateWithdrawn:\n\t\treturn errWithdrawn", "\tcase StateWithdrawn:\n\t\treturn nil")' $app -run TestAWaitingOrWithdrawnVersionNeverMakesPages
mutate "a replaced version keeps working for ever" internal/templates/offer.go \
  's.replace("now.Sub(*v.SupersededAt) < formLifetime", "now.Sub(*v.SupersededAt) > -formLifetime")' $app -run TestTheApprovedVersionStaysInUseWhileANewOneWaits
mutate "a withdrawal leaves the replaced version in use" internal/templates/approval.go \
  's.replace("state IN (\x27approved\x27, \x27superseded\x27)", "state IN (\x27approved\x27)")' $app -run TestTheApprovedVersionStaysInUseWhileANewOneWaits
mutate "a set is not checked again in its transaction" internal/templates/offer.go \
  's.replace("\treturn usableFor(st, v, now)\n}", "\t_ = v\n\treturn nil\n}")' $app -run TestAWithdrawalWhileASetIsMadeRefusesTheSet
mutate "an owner tries a draft that publishes at once" internal/templates/sets.go \
  's.replace("\t\tp.version.Manifest.Publish = false\n", "")' $app -run TestAWaitingOrWithdrawnVersionNeverMakesPages
mutate "self-approval with four eyes on" internal/templates/approval.go \
  's.replace("\ton, err := fourEyesOn(ctx, q, st.t.SpaceID)\n\treturn !on, err", "\t_, err := fourEyesOn(ctx, q, st.t.SpaceID)\n\treturn true, err")' $app -run TestNobodyApprovesTheirOwnVersionWhenFourEyesAreOn
mutate "a manager publishes directly with four eyes on" internal/templates/access.go \
  's.replace("\ton, err := fourEyesOn(ctx, q, st.t.SpaceID)\n\treturn !on, err", "\t_, err := fourEyesOn(ctx, q, st.t.SpaceID)\n\treturn true, err")' $app -run TestNobodyApprovesTheirOwnVersionWhenFourEyesAreOn
mutate "a manager of templates turns four eyes off" internal/templates/approval.go \
  's.replace("return s.perms.RequireSpace(ctx, q, c.UserID, *spaceID, permissions.SpaceAdminister)", "return s.perms.RequireSpace(ctx, q, c.UserID, *spaceID, permissions.SpaceTemplates)")' $app -run TestNobodyApprovesTheirOwnVersionWhenFourEyesAreOn
mutate "a version is decided on twice" internal/templates/approval.go \
  's.replace("\t\tif v.State != StateWaiting {\n\t\t\treturn s.alreadyDecided", "\t\tif false {\n\t\t\treturn s.alreadyDecided")' $app -run TestTwoApproversAtOnceMakeOneDecision
mutate "approval does not check the template again" internal/templates/approval.go \
  's.replace("if _, err := s.checkVersion(ctx, tx, t, v.Manifest, forUse); err != nil {", "if _, err := s.checkVersion(ctx, tx, t, v.Manifest, forUse); err != nil \x26\x26 false {")' $app -run TestApprovalChecksTheTemplateAgain
mutate "an older draft is proposed" internal/templates/approval.go \
  's.replace("\t\tif err := requireNewest(ctx, tx, id, v); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif !slices.Contains", "\t\tif !slices.Contains")' $app -run TestOnlyTheNewestVersionIsProposed
mutate "a proposer hides a template" internal/templates/templates.go \
  's.replace("\t\t\tin.Hidden, in.Promoted = t.Hidden, t.Promoted\n", "")' $app -run TestAProposerNeitherApprovesNorPublishes
mutate "an owner who left the space reads the template" internal/templates/access.go \
  's.replace("return st.mayEdit() || (st.owner \x26\x26 st.reader)", "return st.mayEdit() || st.owner")' $app -run TestWhoSeesATemplateInEachState
mutate "template.propose is not split off page.create in SQL" internal/db/migrations/0070_template_rights.sql \
  's.replace("\x27database.create\x27, \x27template.propose\x27]", "\x27database.create\x27]")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "managers see a draft nobody proposed" internal/templates/access.go \
  's.replace("return st.t.TemplateVersion > 0 || st.t.State != StateDraft || proposed || !ownerActive", "return true || proposed || !ownerActive")' $app -run TestWhoSeesATemplateInEachState
mutate_web "the form: below takes the bound itself" src/template-conditions.ts \
  's.replace("    case \x27lt\x27:\n      return a < b;", "    case \x27lt\x27:\n      return a <= b;")' src/template-conditions.test.ts
mutate_web "the form: an empty value is treated as not empty" src/template-conditions.ts \
  's.replace("const empty = value === \x27\x27;", "const empty = false;")' src/template-conditions.test.ts
mutate_web "the form: is not on an empty value is false" src/template-conditions.ts \
  's.replace("if (empty) return t.op === \x27is_not\x27 || t.op === \x27ne\x27 || t.op === \x27excludes\x27;", "if (empty) return false;")' src/template-conditions.test.ts
mutate_web "the form: a condition tests a later question" src/template-conditions.ts \
  's.replace("if (s.later.has(name)) return \x27later_field\x27;", "")' src/template-conditions.test.ts
mutate "the link filter tells hidden from gone" internal/pages/content.go \
  's.replace("AND k.target_id NOT IN (SELECT g.page_id FROM perm_visible_pages($1, $23) g)))", "AND k.target_id NOT IN (SELECT g.id FROM pages g WHERE g.status <> \x27trashed\x27 AND $1::uuid IS NOT NULL)))")' $app -run TestABrokenLinkFilterTreatsHiddenPagesAsGone
mutate "reading a round ignores restrictions" internal/permissions/evaluate.go \
  's.replace("for _, level := range p.ViewChain {", "for _, level := range p.ViewChain {\n\t\tif in.Action == ActionApprovalRead {\n\t\t\tbreak\n\t\t}")' $perms -run TestApprovalReadIsViewWithoutTheDraftRule
# History, origin, search, export and automation of guided templates (spec 074, wave GT5).
mutate "the origin is copied by a page copy" internal/pages/tree.go \
  's.replace("\t\tif !in.IncludeChildren {\n\t\t\treturn nil\n\t\t}\n\t\treturn s.copyChildren", "\t\tif _, err := tx.Exec(ctx, `INSERT INTO page_template_origin (page_id, set_id, template_id, version, entry_key, created_by) SELECT $1, set_id, template_id, version, entry_key, created_by FROM page_template_origin WHERE page_id = $2`, out.ID, p.ID); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif !in.IncludeChildren {\n\t\t\treturn nil\n\t\t}\n\t\treturn s.copyChildren")' $app -run TestMovingKeepsTheOriginAndCopyingDoesNot
mutate "an import is approved without review" internal/templates/bundle.go \
  's.replace("if _, err := s.saveVersion(ctx, tx, c, t, m, keepAsDraft); err != nil {", "if _, err := s.saveVersion(ctx, tx, c, t, m, approveAtOnce); err != nil {")' $app -run TestAnImportIsADraftOfTheImporterThatOnlyApprovalPutsInUse
mutate "an export carries the people of a restriction" internal/templates/bundle.go \
  's.replace("\t\t\tif sub.Type != permissions.SubjectGroup {\n\t\t\t\tpeople++\n\t\t\t\tcontinue\n\t\t\t}\n", "")' $app -run TestAnExportCarriesNoRightsNoStateAndNoPersonOfItsInstallation
mutate "an import keeps a person of the file on a restriction" internal/templates/bundle.go \
  's.replace("\t\t\t\tpeople++\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tsubjects = append(subjects, permissions.Subject{Type: permissions.SubjectGroup, ID: sub.ID})", "\t\t\t\tsubjects = append(subjects, permissions.Subject{Type: sub.Type, ID: sub.ID})\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tsubjects = append(subjects, permissions.Subject{Type: permissions.SubjectGroup, ID: sub.ID})")' $app -run TestAnImportNeverPutsAPersonOfTheFileOnARestriction
mutate "an import opens a restriction it emptied" internal/templates/bundle.go \
  's.replace("if people > 0 \x26\x26 len(subjects) == 0 {", "if false {")' $app -run TestAnImportNeverPutsAPersonOfTheFileOnARestriction
mutate "a group that is not here needs no choosing again" internal/templates/bundle.go \
  's.replace("\t\t\tr.ChooseAgain = true\n", "")' $app -run TestAnImportNamingAGroupThatIsNotHereKeepsTheRestrictionAndWaits
mutate "sending the lists back clears the mark to choose again" internal/templates/entries.go \
  's.replace("again := e.Restrictions.ChooseAgain \x26\x26 e.Restrictions.sameSubjects(in.Restrictions)", "again := false \x26\x26 e.Restrictions.sameSubjects(in.Restrictions)")' $app -run TestAnImportIsADraftOfTheImporterThatOnlyApprovalPutsInUse
mutate "a version in use may still have lists to choose again" internal/templates/versions.go \
  's.replace("\tif use != forUse {\n\t\treturn nil\n\t}\n\tvar named []permissions.Subject", "\tif use == forUse || true {\n\t\treturn nil\n\t}\n\tvar named []permissions.Subject")' $app -run 'TestAnImportIsADraftOfTheImporterThatOnlyApprovalPutsInUse|TestAnImportNamingAGroupThatIsNotHereKeepsTheRestrictionAndWaits'
mutate "the gallery search ignores the users list" internal/templates/templates.go \
  's.replace("\"SELECT \"+columns+\" \"+joins+\" \"+galleryFilter+gallerySearch+", "\"SELECT \"+columns+\" \"+joins+\" WHERE NOT t.hidden AND ($2::uuid IS NOT NULL) AND ($3 OR NOT $3) AND ($4::uuid[] IS NOT NULL OR true)\"+gallerySearch+")' $app -run TestTheGallerySearchNeverReturnsATemplateOutsideItsAudience
mutate "the search filter stands for a template outside the audience" internal/templates/origin.go \
  's.replace("\t\tif seen {\n\t\t\tout = append(out, t.ID)", "\t\tif seen || true {\n\t\t\tout = append(out, t.ID)")' $app -run TestTemplateInSearchFindsOnlyPagesFromTemplatesTheReaderMaySee
mutate "a hidden template name searches without its filter" internal/search/search.go \
  's.replace("return q.FromTemplates \x26\x26 len(parsed.Templates) \x3e 0 \x26\x26 len(q.Templates) == 0", "return false")' $app -run TestTemplateInSearchFindsOnlyPagesFromTemplatesTheReaderMaySee
mutate "the origin names the template to whoever reads the page" internal/templates/origin.go \
  's.replace("\tseen, err := s.maySee(ctx, s.pool, st)\n\tif err != nil || !seen {", "\tseen, err := s.maySee(ctx, s.pool, st)\n\tif err != nil || (!seen \x26\x26 false) {")' $app -run TestTheOriginNamesTheTemplateOnlyToWhoMaySeeIt
mutate "the sets of a version list a page the manager cannot see" internal/templates/origin.go \
  's.replace("\t\tif !ok {\n\t\t\tcontinue\n\t\t}\n\t\tf.row.Root = \x26ref", "\t\tif !ok \x26\x26 false {\n\t\t\tcontinue\n\t\t}\n\t\tf.row.Root = \x26ref")' $app -run TestTheSetsOfAVersionNeverShowAPageTheManagerCannotSee
mutate "anyone who uses a template lists its sets" internal/templates/origin.go \
  's.replace("if _, err := s.requireTo(ctx, s.pool, c, t, standing.manages); err != nil {\n\t\treturn out, err\n\t}\n\tif _, err := versionAt", "if _, err := s.requireTo(ctx, s.pool, c, t, func(standing) bool { return true }); err != nil {\n\t\treturn out, err\n\t}\n\tif _, err := versionAt")' $app -run TestTheSetsOfAVersionNeverShowAPageTheManagerCannotSee
mutate "a rule uses a template with nothing approved" internal/templates/rule.go \
  's.replace("\tif t.TemplateVersion == 0 {\n\t\treturn SetResult{}, errRuleNothingApproved\n\t}\n\tasked", "\tasked")' $app -run TestARuleUsesTheApprovedVersionAndSaysWhyItMadeNothing
mutate "a rule is let through with a question it cannot answer" internal/templates/rule.go \
  's.replace("\tif len(asked) \x3e 0 {\n\t\treturn SetResult{}, errRuleAsks(asked[0])", "\tif len(asked) \x3c 0 {\n\t\treturn SetResult{}, errRuleAsks(asked[0])")' $app -run TestARuleUsesTheApprovedVersionAndSaysWhyItMadeNothing
mutate "a rule uses the newest version" internal/automation/actions.go \
  's.replace("_, err := s.Templates.UseForRule(ctx, r.caller, *a.TargetID,", "_, err := s.Templates.Use(ctx, r.caller, *a.TargetID,")' $app -run TestARuleUsesTheApprovedVersionAndSaysWhyItMadeNothing
mutate "the change list misses a removed page" internal/templates/changes.go \
  's.replace("\t\tif _, _, kept := after.entry(e.Key); !kept {\n\t\t\tout = append(out, SettingChange{Code: ChangeEntryRemoved", "\t\tif _, _, kept := after.entry(e.Key); kept \x26\x26 !kept {\n\t\t\tout = append(out, SettingChange{Code: ChangeEntryRemoved")' ./internal/templates/ -run TestTheChangeListNamesEveryKindOfChange
mutate "the change list misses a question made required" internal/templates/changes.go \
  's.replace("\tif old.Required != f.Required {", "\tif old.Required != f.Required \x26\x26 false {")' ./internal/templates/ -run TestTheChangeListNamesEveryKindOfChange
mutate "the change list misses a changed condition" internal/templates/changes.go \
  's.replace("\tif !sameJSON(old.Condition, e.Condition) {", "\tif false {")' ./internal/templates/ -run TestTheChangeListNamesEveryKindOfChange
mutate "a manager reaches administer" internal/permissions/manage.go \
  's.replace("if !d.Allowed && touchesAdminister {", "if !d.Allowed && touchesAdminister && len(after) < 0 {")' $app -run TestManager
mutate "administer does not imply managing access" internal/permissions/evaluate.go \
  's.replace("holds(in, SpaceManageAccess) || holds(in, SpaceAdminister)", "holds(in, SpaceManageAccess)")' $perms
mutate "SQL: an expired account stays active" internal/db/migrations/0010_people.sql \
  's.replaceAll("AND (x.expires_at IS NULL OR x.expires_at > now())", "")' $perms -run TestMatrixSQL
mutate "LoadUser: an expired account stays active" internal/permissions/service.go \
  's.replace("u.Active = activeAt(status, expires, time.Now())", "u.Active = status == \"active\"")' $perms -run TestMatrixSQL
mutate "a guest sees everyone" internal/permissions/evaluate.go \
  's.replace("return target.ID == viewer.ID || slices.Contains(viewer.Global, globalViewProfiles) || target.SharedSpace", "return true")' $perms -run TestMatrixPeople
mutate "SQL: a guest sees everyone" internal/db/migrations/0083_example_people.sql \
  's.replace("AND (t.id = u\n        OR perm_has_global(u, \x27view_profiles\x27)", "AND (true\n        OR perm_has_global(u, \x27view_profiles\x27)")' $perms -run TestMatrixPeople
mutate "a reset link works twice" internal/identity/factors.go \
  's.replace("\"DELETE FROM auth_challenges WHERE token_hash = $1 AND kind = $2 RETURNING user_id, data, expires_at\"", "\"SELECT user_id, data, expires_at FROM auth_challenges WHERE token_hash = $1 AND kind = $2\"")' $app -run TestAResetLink
mutate "a reset says whether the address is known" internal/identity/lifecycle.go \
  's.replace("if errors.Is(err, pgx.ErrNoRows) {\n\t\treturn nil\n\t}\n\tif err != nil {\n\t\treturn err\n\t}\n\tif _, err := s.pool.Exec(ctx, \"DELETE FROM auth_challenges WHERE kind = $1 AND user_id = $2\"", "if errors.Is(err, pgx.ErrNoRows) {\n\t\treturn s.send(ctx, s.pool, AccountMail{To: email, Kind: MailReset})\n\t}\n\tif err != nil {\n\t\treturn err\n\t}\n\tif _, err := s.pool.Exec(ctx, \"DELETE FROM auth_challenges WHERE kind = $1 AND user_id = $2\"")' $app -run TestAResetLink
mutate "a read token writes" internal/identity/scopes.go \
  's.replace("ScopeRead:   {ScopeContentRead, ScopePeopleRead, ScopeAccountRead},\n\tScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeContentShare", "ScopeRead:   {ScopeContentRead, ScopePeopleRead, ScopeAccountRead, ScopeContentWrite},\n\tScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeContentShare")' $app -run 'TestTokens|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow'
mutate "a token reaches account security" internal/httpapi/server.go \
  's.replace("case p.ViaToken && a.sessionOnly:", "case p.ViaToken && len(r.Method) < 0:")' $app -run TestTokens
mutate "sensitive lets anything through" internal/httpapi/server.go \
  's.replace("case a.sensitive && time.Since(p.ConfirmedAt) > identity.ReauthWindow:", "case a.sensitive && time.Since(p.ConfirmedAt) < 0:")' $app -run TestEverySensitive
mutate "a write passes during maintenance" internal/httpapi/middleware.go \
  's.replace("if state.On {", "if state.On && len(r.Method) < 0 {")' $app -run TestMaintenance
mutate "a dangerous CSV cell passes" internal/csvout/csvout.go \
  's.replace("return \"\x27\" + s", "return s")' $app -run TestWhoHasAccess
mutate "a failing accent is accepted" internal/settings/sections.go \
  's.replace("if contrast(a, b) < normalTextRatio {", "if contrast(a, b) < 0 {")' $app -run TestAnAccent
mutate "SVG passes as a logo" internal/settings/logo.go \
  's.replace("if !slices.Contains(logoTypes, contentType) {", "if len(contentType) < 0 && !slices.Contains(logoTypes, contentType) {")' $app -run TestALogo
mutate "a space audit shows a hidden title" internal/pages/lists.go \
  's.replace("row.ObjectID, row.Details = \"\", nil", "row.ObjectType = e.ObjectType")' $app -run TestASpaceAudit
mutate "polling keeps a session alive" internal/httpapi/middleware.go \
  's.replace("if r.Header.Get(backgroundHeader) != \"\" || isQuietRoute(r) {", "if len(r.Method) < 0 {")' $app -run TestPolling
mutate "a leaked password is accepted" internal/identity/lifecycle.go \
  's.replace("if s.blocklist[lower] || filter.Contains(lower) {", "if s.blocklist[lower] || (len(lower) < 0 && filter.Contains(lower)) {")' $app -run TestANewPassword
mutate "the sign-in question can be put off for ever" internal/identity/lifecycle.go \
  's.replace("out.Prompt = out.Weak && (after == nil || !s.now().Before(*after))", "out.Prompt = out.Weak && after == nil")' $app -run TestPeopleAreAsked
mutate "picture metadata survives" internal/people/picture.go \
  's.replace("if err := png.Encode(&out, scaled(img, crop)); err != nil {\n\t\treturn nil, err\n\t}\n\treturn out.Bytes(), nil", "_ = png.Encode\n\t_ = scaled\n\t_ = img\n\t_ = &out\n\treturn data, nil")' $app -run TestAPicture
mutate "anonymising leaves the profile" internal/httpapi/handlers_console.go \
  's.replace("if err := s.deps.People.Forget(r.Context(), id); err != nil {", "if err := error(nil); err != nil {")' $app -run TestAnonymising

mutate "a changed anchor passes" internal/audit/prune.go \
  's.replace("a.publicKey.Verify(signature.ContextAnchor, anchorMessage(a.seq, a.prevHash), a.signature)", "len(a.signature) >= 0")' $app -run TestPruningLeaves
mutate "a damaged chain is pruned" internal/audit/prune.go \
  's.replace("if !check.OK {", "if !check.OK && len(check.Reason) < 0 {")' $app -run TestPruningADamaged
mutate "jobs run during maintenance" internal/jobs/jobs.go \
  's.replace("err != nil || held {", "err != nil || held \x26\x26 s == nil {")' $app -run TestMaintenanceHolds
mutate "a passkey login needs no local check" internal/identity/passkeys.go \
  's.replace("webauthn.WithUserVerification(protocol.VerificationRequired)", "webauthn.WithUserVerification(protocol.VerificationDiscouraged)")' $app -run TestPasskeysRequire
mutate "a passkey is registered without a local check" internal/identity/passkeys.go \
  's.replace("UserVerification:   protocol.VerificationRequired,", "UserVerification:   protocol.VerificationDiscouraged,")' $app -run TestPasskeysRequire
mutate "adding a passkey needs no proof" internal/httpapi/handlers_identity.go \
  's.replace("\"POST /api/v1/me/passkeys/begin\", Sensitive(me)", "\"POST /api/v1/me/passkeys/begin\", me")' $app -run TestFactorChanges
mutate "removing a passkey needs no proof" internal/httpapi/handlers_identity.go \
  's.replace("\"DELETE /api/v1/me/passkeys/{id}\", Sensitive(me)", "\"DELETE /api/v1/me/passkeys/{id}\", me")' $app -run TestFactorChanges
mutate "turning off a factor needs no proof" internal/httpapi/handlers_identity.go \
  's.replace("\"POST /api/v1/me/totp/disable\", Sensitive(me)", "\"POST /api/v1/me/totp/disable\", me")' $app -run TestFactorChanges
mutate "a typed address reaches the audit log" internal/identity/identity.go \
  's.replace("details[\"address_hash\"] = hex.EncodeToString(sum)", "details[\"address_hash\"] = hex.EncodeToString(sum) + f.email")' $app -run TestAFailedLogin
mutate "checkpoints are not checked" internal/audit/checkpoint.go \
  's.replace("res.Checkpoints, err = VerifyCheckpoints(ctx, q, roots)", "res.Checkpoints, err = 1, nil")' $app -run TestABadCheckpoint
mutate "a damaged log stays out of the console" internal/console/console.go \
  's.replace("\tif damaged {", "\tif damaged && len(out) < 0 {")' $app -run TestABadCheckpoint
mutate "recovery codes hold 80 bits" internal/identity/factors.go \
  's.replace("recoveryCodeBytes = 16", "recoveryCodeBytes = 10")' ./internal/identity/ -run TestARecoveryCode
mutate "an administrator's reset leaves sessions" internal/identity/factors.go \
  's.replace("_, err := tx.Exec(ctx, \"DELETE FROM sessions WHERE user_id = $1\", id)\n\t\treturn err\n\t})\n}\n\nfunc (s *Service) removeTOTP", "return nil\n\t})\n}\n\nfunc (s *Service) removeTOTP")' $app -run TestAnAdministratorsReset
mutate "an expired SCIM token works" internal/scim/scim.go \
  's.replace(" AND expires_at > now()`, hash(token))", "`, hash(token))")' $app -run TestSCIMTokensEnd
mutate "an administrator reads a hidden title on the screen" internal/pages/lists.go \
  's.replace("if id := auditedContent(e); id != \"\" && !visible[id] {", "if id := auditedContent(e); id != \"\" && len(id) < 0 {")' $app -run TestAnAdministratorSeesACensored
mutate "an export shows a hidden title" internal/audit/audit.go \
  's.replace("\t\te, err := f.read(row.payload, row.part)", "\t\tuncensored := f\n\t\tuncensored.Censor = nil\n\t\te, err := uncensored.read(row.payload, row.part)")' $app -run TestAnAdministratorSeesACensored
mutate "the note on a page shows its title" internal/pages/lists.go \
  's.replace("if !note.Readable {", "if !note.Readable && len(note.Title) < 0 {")' $app -run TestAnAdministratorSeesACensored
mutate "the grace period never ends" internal/app/app.go \
  's.replace("if time.Since(created) < settings.SecondFactorGrace {", "if time.Since(created) > 0 {")' $app -run TestAdministratorsNeedASecondFactor
mutate "a name goes into the chain" internal/audit/audit.go \
  's.replace("if !slices.Contains(personalDetails, key) {", "if len(key) > 0 || !slices.Contains(personalDetails, key) {")' $app -run TestPersonalDataInTheAuditLog
mutate "erasing leaves the personal part" internal/identity/lifecycle.go \
  's.replace("erased, err := audit.ErasePersonal(ctx, tx, id.String())", "erased, err := int64(0), error(nil)")' $app -run TestPersonalDataInTheAuditLog
mutate "a changed personal part is not noticed" internal/audit/audit.go \
  's.replace("if part != nil && personalDigest(salt, *part) != e.PersonalDigest {", "if part != nil && len(salt) < 0 {")' $app -run TestChangingAPersonalPart
mutate "the queue reads the link of an account mail" internal/app/account_mail.go \
  's.replace("sealed, err := m.keyring.Seal(body, accountMailContext)", "sealed, err := body, error(nil)")' $app -run TestAResetMail
mutate "a sent account mail stays sealed in the queue" internal/mail/queue.go \
  's.replace("last_error = \x27\x27, sealed = NULL,", "last_error = \x27\x27,")' $app -run TestAResetMail
mutate "mail goes out during maintenance" internal/mail/queue.go \
  's.replace("if err != nil || held {", "if err != nil || (held && s == nil) {")' $app -run TestMailWaits
mutate "the audit log stays for ever without a reason" internal/settings/sections.go \
  's.replace("strings.TrimSpace(r.LongerBecause) == \"\"", "len(r.LongerBecause) < 0")' $app -run TestTheAuditLogStays
mutate "anonymising leaves the watches" internal/identity/lifecycle.go \
  's.replace("\"group_members\", \"follows\", \"watches\", \"comment_seen\",", "\"group_members\", \"follows\", \"comment_seen\",")' $app -run TestAnonymisingLeavesTheId
mutate "a rotated token keeps its full life" internal/scim/scim.go \
  's.replace("SET expires_at = LEAST(expires_at, $2)", "SET expires_at = GREATEST(expires_at, $2)")' $app -run TestSCIMTokensEnd
mutate "a notification reaches someone who cannot see the page" internal/notify/notify.go \
  's.replace("if err != nil || !allowed {\n\t\treturn err\n\t}\n\tdata, err :=", "if err != nil || (!allowed && len(r.Type) < 0) {\n\t\treturn err\n\t}\n\tdata, err :=")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "the bell shows a page you lost" internal/notify/list.go \
  's.replaceAll("JOIN (SELECT page_id FROM perm_visible_pages($1, ` + spaces + `) UNION SELECT page_id FROM perm_review_pages($1, ` + spaces + `)\n\t\tUNION SELECT page_id FROM perm_template_notice_pages($1, ` + spaces + `)) v ON v.page_id = n.page_id", "JOIN (SELECT id AS page_id FROM pages, (SELECT $1::uuid) x) v ON v.page_id = n.page_id")' $app -run TestWatchersHearOnceAndLosingAccessEndsIt
mutate "mail about a page you lost still goes out" internal/notify/render.go \
  's.replace("s.pool.Query(ctx, visibleRows(\"$4\")+", "s.pool.Query(ctx, strings.Replace(visibleRows(\"$4\"), \"JOIN (SELECT page_id FROM perm_visible_pages($1, $4) UNION SELECT page_id FROM perm_review_pages($1, $4)\\n\\t\\tUNION SELECT page_id FROM perm_template_notice_pages($1, $4)) v ON v.page_id = n.page_id\", \"JOIN (SELECT id AS page_id FROM pages, (SELECT $1::uuid) x) v ON v.page_id = n.page_id\", 1)+")' $app -run TestMailIsWrittenWhenSentAndChecksAccessAgain
mutate "people hear about their own actions" internal/notify/notify.go \
  's.replace("(r.UserID == r.ActorID && !choices.NotifyOwn)", "(len(r.Type) < 0 && !choices.NotifyOwn)")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
# Wave PF2b (spec 122, M2): an event is delivered to all its people at once. Deliver, which asks
# one person at a time, is the rule that the tests of the set path compare with.
mutate "an event tells someone who cannot see the page" internal/notify/deliver.go \
  's.replace("heard[i] = readers[rows[i].UserID]", "heard[i] = readers[rows[i].UserID] || len(readers) >= 0")' ./internal/notify/ -run '^(TestEverySetAnswerEqualsTheAnswerForOnePerson|TestNobodyWhoMayNotSeeAPageIsToldOfIt|TestDeliverAllStoresWhatDeliverStoresRowAfterRow)$'
mutate "the readers of a page are everybody asked" internal/notify/deliver.go \
  's.replace("\"SELECT user_id FROM perm_page_readers($1, $2)\"", "\"SELECT u FROM unnest($2::uuid[]) u WHERE $1::uuid IS NOT NULL\"")' ./internal/notify/ -run '^(TestEverySetAnswerEqualsTheAnswerForOnePerson|TestNobodyWhoMayNotSeeAPageIsToldOfIt|TestDeliverAllStoresWhatDeliverStoresRowAfterRow)$'
mutate "a row that needs more than reading is asked as a reading" internal/notify/deliver.go \
  's.replace("case asksOnePerson(r) || limited:", "case limited:")' ./internal/notify/ -run '^(TestEverySetAnswerEqualsTheAnswerForOnePerson|TestNobodyWhoMayNotSeeAPageIsToldOfIt|TestDeliverAllStoresWhatDeliverStoresRowAfterRow)$'
mutate "a credential limit is left out of an event" internal/notify/deliver.go \
  's.replace("case asksOnePerson(r) || limited:", "case asksOnePerson(r) || (limited \x26\x26 len(rows) < 0):")' ./internal/notify/ -run '^TestASetAnswerKeepsTheLimitOfACredential$'
mutate "a person hears the first reason even when they may not hear it" internal/notify/deliver.go \
  's.replace("if !heard[i] || seen[key] {", "if (!heard[i] \x26\x26 i < 0) || seen[key] {")' ./internal/notify/ -run '^(TestEverySetAnswerEqualsTheAnswerForOnePerson|TestNobodyWhoMayNotSeeAPageIsToldOfIt|TestDeliverAllStoresWhatDeliverStoresRowAfterRow)$'
mutate "an event tells people of their own work" internal/notify/deliver.go \
  's.replace("(r.UserID == r.ActorID \x26\x26 !own.NotifyOwn)", "(len(r.Type) < 0 \x26\x26 !own.NotifyOwn)")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "an event tells people what they turned off" internal/notify/deliver.go \
  's.replace("if channel == ChannelOff ||", "if false ||")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "a rule that sends e-mail sends none through an event" internal/notify/deliver.go \
  's.replace("if r.ForceMail {\n\t\t\tchannel = ChannelMail", "if false {\n\t\t\tchannel = ChannelMail")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "an event is mailed again when it is handled again" internal/notify/deliver.go \
  's.replace("ok \x26\x26 w.channel == ChannelMail", "(ok || true) \x26\x26 w.channel == ChannelMail")' ./internal/notify/ -run '^TestAnEventHandledTwiceTellsAndMailsOnce$'
mutate "a row for the digest is counted as digested" internal/notify/deliver.go \
  's.replace("c.digests = append(c.digests, w.channel == ChannelDigest)", "c.digests = append(c.digests, false)")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "a row for editors reaches readers" internal/notify/deliver.go \
  's.replace("c.needsEdit = append(c.needsEdit, r.NeedsEdit)", "c.needsEdit = append(c.needsEdit, false)")' ./internal/notify/ -run '^TestDeliverAllStoresWhatDeliverStoresRowAfterRow$'
mutate "an event is stored one statement at a time" internal/notify/fanout.go \
  's.replace("return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return work(tx) })", "return work(s.pool)")' ./internal/notify/ -run '^(TestAPublishedPageCostsTheSameForEveryNumberOfPeople|TestAnEventThatFailsLeavesNothingBehind)$'
mutate "an event reaches people one question at a time" internal/notify/deliver.go \
  's.replace("case asksOnePerson(r) || limited:", "case asksOnePerson(r) || limited || true:")' ./internal/notify/ -run '^(TestAPublishedPageCostsTheSameForEveryNumberOfPeople|TestAThousandWatchersAreToldInOneEvent)$'
mutate "the people of a page of a set are told in two calls" internal/notify/templates.go \
  's.replace("if err := s.DeliverAll(ctx, q, slices.Concat(rows, mentioned)); err != nil {", "if err := s.DeliverAll(ctx, q, rows); err != nil || s.DeliverAll(ctx, q, mentioned) != nil {")' ./internal/notify/ -run '^TestAPageOfASetQueuesTheMailOfAssignedAndMentionedInOneOrder$'
mutate "an event about a page that is gone fails for a row that needs more than viewing" internal/notify/deliver.go \
  's.replace("if err != nil \x26\x26 !apperr.IsNotFound(err) {", "if err != nil \x26\x26 !(apperr.IsNotFound(err) \x26\x26 len(rows) < 0) {")' ./internal/notify/ -run '^TestAPageThatIsGoneTellsNobody$'
mutate "a group named twice counts its members twice" internal/notify/fanout.go \
  's.replace("groups = distinct(groups)", "groups = slices.Clone(groups)")' ./internal/notify/ -run '^TestAGroupNamedTwiceIsExpandedOnceAndKeepsItsLimit$'
mutate "a row that asks for a review is asked as a reading" internal/notify/deliver.go \
  's.replace("return r.AboutTemplate || r.NeedsEdit || r.NeedsReview", "return r.AboutTemplate || r.NeedsEdit")' ./internal/notify/ -run '^TestRowsThatNeedReviewOrTemplateRightsAreAskedAsTheyAre$'
mutate "a row about a template is asked as a reading" internal/notify/deliver.go \
  's.replace("return r.AboutTemplate || r.NeedsEdit || r.NeedsReview", "return r.NeedsEdit || r.NeedsReview")' ./internal/notify/ -run '^TestRowsThatNeedReviewOrTemplateRightsAreAskedAsTheyAre$'
mutate "a forged unsubscribe token works" internal/notify/unsubscribe.go \
  's.replace("raw, err := s.options.Keyring.Open(sealed, tokenContext)\n\tif err != nil {\n\t\treturn apperr.NotFound()\n\t}", "raw, err := s.options.Keyring.Open(sealed, tokenContext)\n\tif err != nil {\n\t\traw = sealed\n\t}")' $app -run TestUnsubscribeNeedsNoSessionAndCannotBeForged
mutate "mail goes out without TLS" internal/mail/smtp.go \
  's.replace("return errors.New(\"mail: the server does not offer STARTTLS\")", "return errors.Join()")' ./internal/mail/
mutate "sharing gives access" internal/sharing/sharing.go \
  's.replace("missing = append(missing, person)\n\t\t\t\tcontinue\n", "if err := s.perms.GrantEditor(ctx, tx, c, space.ID, person); err != nil {\n\t\t\t\t\treturn err\n\t\t\t\t}\n\t\t\t\tcontinue\n")' $app -run TestSharingOnlyNotifies
mutate "a page manager can widen a whole space" internal/sharing/sharing.go \
  's.replace("if effect == EffectSpaceGrant {\n\t\treturn permissions.SpaceAdminister", "if len(effect) < 0 {\n\t\treturn permissions.SpaceAdminister")' $app -run TestAllowingOpensTheSpaceAndEveryRestriction
mutate "a closed page still takes comments" internal/pages/look.go \
  's.replace("return closed, err\n}", "return false, err\n}")' $app -run TestClosingCommentsStopsNewOnesAtOnce
mutate "comments ignore what pages says about closing" internal/comments/comments.go \
  's.replace("if !on || closed {", "if !on || closed && false {")' $app -run TestClosingCommentsStopsNewOnesAtOnce
mutate "a comment for editors reaches everyone" internal/comments/list.go \
  's.replace("if v.EditorsOnly && !a.canEdit {", "if v.EditorsOnly && !a.canEdit && len(v.Status) < 0 {")' $app -run TestInlineThreadsResolveAndStayWithEditorsUntilPublishing
mutate "a mention reaches a group of any size" internal/notify/fanout.go \
  's.replace("if len(members[group]) <= maxGroupMembers {", "if len(members[group]) >= 0 {")' $app -run TestGroupMentionsAreOffAndHaveALimit
mutate "a silent update reaches watchers" internal/notify/fanout.go \
  's.replace("if err != nil || p.Silent {\n\t\treturn rows, err\n\t}\n\tbase.Data", "if err != nil || (p.Silent \x26\x26 len(p.Mentions) < 0) {\n\t\treturn rows, err\n\t}\n\tbase.Data")' $app -run TestWatchersHearOnceAndLosingAccessEndsIt

mutate "a stored mention keeps the name" internal/document/attrs.go \
  's.replace("out[\"kind\"] = MentionUser\n\t}\n\treturn nil", "out[\"kind\"] = MentionUser\n\t}\n\tout[\"label\"] = in[\"label\"]\n\treturn nil")' $app -run TestAMentionStoresTheIdAndNeverTheName
mutate "search does not find a mentioned person" internal/search/words.go \
  's.replace("WHERE (x.tsv || n.tsv) @@ to_tsquery", "WHERE x.tsv @@ to_tsquery")' $app -run TestAMentionStoresTheIdAndNeverTheName
mutate "an unpublished sentence reaches readers" internal/comments/comments.go \
  's.replace("if reachedReaders(t.anchor, doc) {", "if t.id != uuid.Nil || reachedReaders(t.anchor, doc) {")' $app -run TestInlineThreadsResolveAndStayWithEditorsUntilPublishing
mutate "a reaction changes an archived space" internal/permissions/evaluate.go \
  's.replace("case SpaceView, ActionPageView, ActionApprovalRead, SpaceExport, SpaceAdminister, SpaceManageAccess, AnalyticsView,", "case SpaceView, ActionPageView, ActionApprovalRead, SpaceExport, SpaceAdminister, SpaceManageAccess, AnalyticsView, ActionReact,")' $app -run TestAReactionChangesNothingInAnArchivedSpace
mutate "following tells who exists" internal/watches/watches.go \
  's.replace("if !known || !slices.Contains(facts.Global, identity.PermViewProfiles) {", "if !known || (len(facts.Global) < 0 && !slices.Contains(facts.Global, identity.PermViewProfiles)) {")' $app -run TestFollowingGoesByTheRuleForSeeingPeople
mutate "allowing skips a level out of reach" internal/sharing/sharing.go \
  's.replace("if !canOpenAll(levels) {", "if len(levels) < 0 {")' $app -run TestAllowingAccessNamesEveryLevelAndNeedsThemAll
mutate "a level out of reach shows its title" internal/sharing/sharing.go \
  's.replace("level := Level{Kind: b.Kind, CanManage: d.Allowed}\n\t\tif d.Allowed {", "level := Level{Kind: b.Kind, CanManage: d.Allowed}\n\t\tif len(b.Kind) > 0 {")' $app -run TestAllowingAccessNamesEveryLevelAndNeedsThemAll

mutate "mail ignores the certificate of the server" internal/mail/smtp.go \
  's.replace("return tlsnote.Harden(&tls.Config{ServerName: s.Config.Host, MinVersion: tls.VersionTLS12})", "return tlsnote.Harden(&tls.Config{ServerName: s.Config.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})")' ./internal/mail/
mutate "an unsubscribe token reaches the request log" internal/httpapi/middleware.go \
  's.replace("\"path\", loggedPath(r.URL.Path),", "\"path\", r.URL.Path,")' ./internal/httpapi/
mutate "the words of a removed version live on in a quote" internal/comments/comments.go \
  's.replace("anchor = anchor - \x27exact\x27 - \x27prefix\x27 - \x27suffix\x27 - \x27offset\x27", "anchor = anchor - \x27offset\x27")' $app -run TestRemovingAVersionBlanksTheQuotesOfItsWords
mutate_web "people share what the browser keeps" src/personal.ts \
  's.replace("`${PERSONAL_PREFIX}${person}.${name}`", "`${PERSONAL_PREFIX}${name}`")' src/personal.test.ts
mutate_web "logging out leaves personal data" src/personal.ts \
  's.replace(".filter((key) => key.startsWith(PERSONAL_PREFIX) && !key.includes(UNSAVED_PART))\n    .forEach((key) => localStorage.removeItem(key));\n  sessionStorage.clear();", ".filter((key) => key.startsWith(\"nothing\") && !key.includes(UNSAVED_PART))\n    .forEach((key) => localStorage.removeItem(key));")' src/personal.test.ts
mutate_web "a comment draft stays for ever" src/personal.ts \
  's.replace("draft !== null && now - draft.saved < DRAFT_KEEP_MS", "draft !== null")' src/personal.test.ts

mutate "the example space ignores its setting" internal/example/example.go \
  's.replace("if err != nil || !on {", "if err != nil || (!on \x26\x26 false) {")' $app -run TestTheSettingTurnsTheExampleOff
mutate "a deleted example comes back" internal/example/example.go \
  's.replace("if err != nil || offered {", "if err != nil || (offered && len(offeredMark) < 0) {")' $app -run TestADeletedExampleStaysGone
mutate "an instance with spaces gets an example" internal/example/example.go \
  's.replace("if err != nil || !noSpace {", "if err != nil || (!noSpace \x26\x26 false) {")' $app -run TestAnInstanceWithSpaces
# Spec 104: the Welcome space, its example people and its removal.
mutate "an upgrade gets the example space" internal/db/migrations/0083_example_people.sql \
  's.replace("WHERE EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM spaces)", "WHERE false")' $app -run TestAnUpgradedInstallationGetsNoExample
mutate "the database lets an example person hold a credential" internal/db/migrations/0083_example_people.sql \
  's.replace("IF NEW.user_id IS NOT NULL AND is_example_person(NEW.user_id) THEN\n        RAISE", "IF false THEN\n        RAISE")' $app -run TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson
mutate "an example person connects an assistant's app" internal/db/migrations/0083_example_people.sql \
  's.replace("\x27assistant_grants\x27]", "\x27group_members\x27]")' $app -run TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson
mutate "the database lets an example person be an administrator" internal/db/migrations/0083_example_people.sql \
  's.replace("NEW.permission <> \x27use_product\x27 AND is_example_person", "false AND is_example_person")' $app -run TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson
mutate "mail is queued for an example person" internal/db/migrations/0083_example_people.sql \
  's.replace("        RETURN NULL;\n", "        RETURN NEW;\n")' $app -run TestNoMailIsQueuedForAnExamplePerson
mutate "an administrator changes an example person" internal/identity/example_people.go \
  's.replace("\tif example {\n\t\treturn apperr.Conflict", "\tif example \x26\x26 false {\n\t\treturn apperr.Conflict")' $app -run TestAnAdministratorCannotChangeAnExamplePerson
mutate "example people show in the directory" internal/identity/users.go \
  's.replace("WHERE status = \x27active\x27 AND type NOT IN (\x27service\x27, \x27example\x27) AND anonymised_at IS NULL\n\t\t\tORDER BY", "WHERE status = \x27active\x27 AND type <> \x27service\x27 AND anonymised_at IS NULL\n\t\t\tORDER BY")' $app -run TestExamplePeopleAreLeftOutOfListsAndCounts
mutate "the console counts example people" internal/console/console.go \
  's.replace("type NOT IN (\x27service\x27, \x27example\x27)),", "type <> \x27service\x27),")' $app -run TestExamplePeopleAreLeftOutOfListsAndCounts
mutate "an identity provider sees example people" internal/identity/users.go \
  's.replace("AND (NOT $12 OR u.type <> \x27example\x27)", "AND (NOT $12 OR true)")' $app -run TestExamplePeopleAreLeftOutOfListsAndCounts
mutate "removing the example keeps its people" internal/example/example.go \
  's.replace("people, err = s.d.Identity.RemoveExamplePeopleIn(ctx, tx, c)", "people, err = 0, error(nil)")' $app -run TestRemovingTheExampleLeavesNothingBehind
mutate "removing the example keeps the space" internal/example/example.go \
  's.replace("return true, s.d.Spaces.Purge(ctx, tx, c, item)", "return true, func() error { _ = item; return nil }()")' $app -run TestRemovingTheExampleLeavesNothingBehind
mutate "first setup ignores the box" internal/example/example.go \
  's.replace("\tif err := settings.Store(ctx, tx, choiceKey, raw); err != nil {", "\tif err := settings.Store(ctx, tx, choiceKey+\"-\", raw); err != nil {")' $app -run TestFirstSetupCanLeaveTheWelcomeSpaceOut
mutate "the environment does not lock the choice" internal/example/example.go \
  's.replace("\tif s.d.Lock != nil {\n\t\treturn errLocked(s.d.Lock)\n\t}\n\treturn s.d.Settings.Write", "\treturn s.d.Settings.Write")' $app -run TestTheEnvironmentLocksTheWelcomeSpaceSetting
mutate "an example person writes nothing" internal/example/fill.go \
  's.replace("return identity.Caller{UserID: id, System: systemActor, Meta: f.owner.Meta}, nil", "_ = id\n\treturn f.owner, nil")' $app -run TestTheExampleIsWrittenByExamplePeople
mutate "any member can add the example space" internal/httpapi/handlers_reading.go \
  's.replace("Permission(identity.PermAdministrator), s.handleExampleSpace)", "Permission(identity.PermUseProduct), s.handleExampleSpace)")' $app -run TestAnAdministratorCanAddTheExampleLater
# Spec 104, wave EX2: the routes that read and set the example space, the making in one
# transaction, the removal that keeps signed versions, and the table check.
mutate "any member reads the state of the example space" internal/httpapi/handlers_reading.go \
  's.replace("Permission(identity.PermAdministrator), s.handleExampleSpaceState)", "Permission(identity.PermUseProduct), s.handleExampleSpaceState)")' $app -run TestOnlyAnAdministratorReadsTheStateOfTheExampleSpace
mutate "any member sets the example space" internal/httpapi/handlers_reading.go \
  's.replace("Permission(identity.PermAdministrator), s.handleExampleSpaceSettings)", "Permission(identity.PermUseProduct), s.handleExampleSpaceSettings)")' $app -run TestTheSettingOfTheExampleSpaceAnswersWithTheStateItStored
mutate "the setting of the example space ignores what is sent" internal/httpapi/handlers_reading.go \
  's.replace("s.deps.Example.SetAutomatic(r.Context(), s.caller(r), *in.Automatic)", "s.deps.Example.SetAutomatic(r.Context(), s.caller(r), true)")' $app -run TestTheSettingOfTheExampleSpaceAnswersWithTheStateItStored
mutate "the state of the example space needs only a content scope" internal/httpapi/scopes.go \
  's.replace(/("GET \/api\/v1\/admin\/example-space":\s+)"admin\.content:read"/, "$1\"page:read\"")' $app -run 'TestTheWriteScopeNoLongerCoversWhatReachesOutside|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow'
mutate "setting the example space needs only the admin read scope" internal/httpapi/scopes.go \
  's.replace(/("PUT \/api\/v1\/admin\/example-space\/settings":\s+)"admin\.content:write"/, "$1\"admin.content:read\"")' $app -run 'TestTheWriteScopeNoLongerCoversWhatReachesOutside|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow'
mutate "the record of the example space is written after the space" internal/example/example.go \
  's.replace("\t\treturn s.d.Settings.WriteIn(ctx, tx, c, madeKey, made{SpaceID: sp.ID, MadeAt: s.d.Now().UTC(), ByItself: byItself},\n\t\t\tsettings.SafeFields{\"space_id\", \"made_at\", \"by_itself\"})\n\t})\n\treturn sp, ids, err", "\t\treturn nil\n\t})\n\tif err != nil {\n\t\treturn sp, ids, err\n\t}\n\treturn sp, ids, s.d.Settings.Write(ctx, c, madeKey, made{SpaceID: sp.ID, MadeAt: s.d.Now().UTC(), ByItself: byItself},\n\t\tsettings.SafeFields{\"space_id\", \"made_at\", \"by_itself\"})")' $app -run TestTheRecordOfTheExampleSpaceIsWrittenWithTheSpaceOrNotAtAll
mutate "a failed making keeps what it made" internal/example/example.go \
  's.replace("return sp, s.undoMaking(ctx, c, sp.ID, before, err)", "return sp, err")' $app -run 'TestAFailureWhileTheExampleIsFilledTakesWhatWasMadeAway'
mutate "a failed making keeps its record" internal/example/example.go \
  's.replace("if err := restoreRecord(ctx, tx, before); err != nil {", "if err := error(nil); err != nil {")' $app -run 'TestAFailureWhileTheExampleIsFilledTakesWhatWasMadeAway|TestAFailedMakingKeepsTheRecordOfAnEarlierRemoval'
mutate "a failed making forgets an earlier removal" internal/example/example.go \
  's.replace("\tif before.SpaceID == uuid.Nil {\n\t\treturn settings.Forget(ctx, tx, madeKey)\n\t}\n", "\tif true {\n\t\treturn settings.Forget(ctx, tx, madeKey)\n\t}\n")' $app -run TestAFailedMakingKeepsTheRecordOfAnEarlierRemoval
mutate "the worker repeats a making that failed halfway" internal/example/example.go \
  's.replace("if !errors.Is(failure, errUndone) {", "if true {")' $app -run TestAFailureWhileTheExampleIsFilledIsNotTriedAgainByTheWorker
mutate "the worker gives up after a failure before anything was made" internal/example/example.go \
  's.replace("if !errors.Is(failure, errUndone) {", "if false {")' $app -run TestAFailureBeforeAnythingWasMadeIsTriedAgainByTheWorker
mutate "removing the example removes a signed version" internal/example/example.go \
  's.replace("\tif kept {\n", "\tif kept \x26\x26 false {\n")' $app -run 'TestRemovingTheExampleIsRefusedWhileASignedVersionIsKept|TestRemovingTheExampleFromTheTrashIsRefusedWhileASignedVersionIsKept'
mutate "the database lets an example person have a signing step" internal/db/migrations/0085_example_person_signing_step.sql \
  's.replace("CREATE TRIGGER signing_confirmations_no_example_person BEFORE INSERT OR UPDATE OF user_id ON signing_confirmations\n    FOR EACH ROW EXECUTE FUNCTION example_person_refused();", "SELECT 1;")' $app -run TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson
mutate "a table with a way in has no example person trigger" internal/db/migrations/0083_example_people.sql \
  's.replace("\x27known_devices\x27, ", "")' ./internal/db/ -run TestEveryTablePointingAtAPersonIsGuardedOrExplained
mutate "a table with a credential stays off the list of the guard test" internal/db/migrations/0085_example_person_signing_step.sql \
  's.replace("CREATE TRIGGER signing_confirmations_no_example_person BEFORE INSERT OR UPDATE OF user_id ON signing_confirmations\n    FOR EACH ROW EXECUTE FUNCTION example_person_refused();", "SELECT 1;")' ./internal/db/ -run TestEveryTablePointingAtAPersonIsGuardedOrExplained
mutate_web "the example section offers Add while the space exists" src/example-space.ts \
  's.replace("add: state.space === null", "add: true")' src/example-space.test.ts
mutate_web "the example section leaves the example people behind" src/example-space.ts \
  's.replace("remove: state.space !== null || state.people > 0", "remove: state.space !== null")' src/example-space.test.ts

mutate "changes in a mail are not escaped" internal/document/changes.go \
  's.replace("text := html.EscapeString(w.Text)", "text := w.Text")' ./internal/document/
mutate "added text in a mail is not escaped" internal/document/changes.go \
  's.replace("html.EscapeString(text) + `</`", "text + `</`")' ./internal/document/

mutate "a mail shows changes without the setting" internal/notify/render.go \
  's.replace("if !allowed || (i.Type != TypePageChanged \x26\x26 i.Type != TypeVersionApproved) || from \x3c 1 {", "if (i.Type != TypePageChanged \x26\x26 i.Type != TypeVersionApproved) || from \x3c 1 {")' $app -run TestAMailShowsNoChanges
mutate "a mail of changes reads through access" internal/notify/list.go \
  's.replace("AND (n.page_id IS NULL OR v.page_id IS NOT NULL)", "AND true")' $app -run TestAMailAboutAChangeGoesNowhere

mutate "a move leaves comments behind" internal/pages/move.go \
  's.replace("var tablesWithSpace = []string{\"comments\", ", "var tablesWithSpace = []string{")' $app -run TestAMoveTakesEveryRowOfTheBranchAlong
mutate "a move leaves the trash behind" internal/pages/move.go \
  's.replace("OR object_id IN (SELECT id FROM comments WHERE page_id = ANY($1))", "")' $app -run TestAMoveTakesEveryRowOfTheBranchAlong
# perm_visible_comments, perm_editable_pages and perm_listed_pages live in migration 0078 since
# spec 096, which gave each a credential's spaces; the bodies before it are replaced on migrating.
mutate "search shows a thread for editors" internal/db/migrations/0078_credential_limits.sql \
  's.replace("AND (NOT c.editors_only OR c.page_id IN (SELECT e.page_id FROM perm_editable_pages(u, allowed) e))", "")' $app -run TestCommentSearchFollowsTheRuleOfAComment
mutate "search shows a comment in the trash" internal/db/migrations/0078_credential_limits.sql \
  's.replace("WHERE c.trash_item_id IS NULL AND NOT c.purged", "WHERE NOT c.purged")' $app -run TestCommentSearchFollowsTheRuleOfAComment
mutate "an edit restriction does not count for a thread" internal/db/migrations/0078_credential_limits.sql \
  's.replace("WHERE r.kind = \x27edit\x27\n        GROUP BY r.page_id", "WHERE r.kind = \x27none\x27\n        GROUP BY r.page_id")' $app -run TestCommentVisibilityAgreesWithTheCheckOnOneComment
mutate "a reaction works on an archived page" internal/permissions/evaluate.go \
  's.replace("case ActionPageView, ActionApprovalRead, SpaceExport, SpaceAdminister, ActionPageDelete, PageArchive, RestrictionManage, AnalyticsView:", "case ActionPageView, ActionApprovalRead, ActionReact, SpaceExport, SpaceAdminister, ActionPageDelete, PageArchive, RestrictionManage, AnalyticsView:")' $app -run TestAReactionChangesNothingOnAnArchivedPageOrInAnArchivedSpace
mutate "a removed version lives on in a quote" internal/pages/versions.go \
  's.replace("if err := comments.BlankQuotes(ctx, tx, c, id, removed, current); err != nil {", "_ = removed\n\t\tif err := comments.BlankQuotes(ctx, tx, c, id, current, current); err != nil {")' $app -run TestRemovingAVersionBlanksTheQuotesThatHoldIt
mutate "nodes hand out rights at the same time" internal/db/db.go \
  's.replace("pollLock(ctx, tx, \"SELECT pg_try_advisory_xact_lock($1)\")", "pollLock(ctx, tx, \"SELECT $1::bigint IS NOT NULL\")")' ./internal/db/ -count=5 -run TestGrantApp

mutate "an export holds a hidden page" internal/pages/export.go \
  's.replace("JOIN perm_visible_pages($1, $4) vis ON vis.page_id = p.id", "JOIN (SELECT id AS page_id, $4::uuid[] AS c FROM pages WHERE $1::uuid IS NOT NULL) vis ON vis.page_id = p.id")' $app -run TestExportLeavesOutWhatThePersonCannotSee
mutate "anyone can fetch an export" internal/exchange/export.go \
  's.replace("FROM export_runs WHERE id = $1 AND created_by = $2`, id, c.UserID", "FROM export_runs WHERE id = $1 AND $2::uuid IS NOT NULL`, id, c.UserID")' $app -run TestOnlyTheOwnerDownloadsAnExport
mutate "a file stays open after a page is hidden" internal/exchange/export.go \
  's.replace("if hidden > 0 {", "if hidden < 0 {")' $app -run TestAFileIsRefusedOnceAPageInItIsHidden
mutate "restricted pages go along unasked" internal/exchange/export.go \
  's.replace("if restricted[p.ID] {", "if restricted[p.ID] && false {")' $app -run TestRestrictedPagesStayOutUntilChosen
mutate "a format that is off still works" internal/exchange/policy.go \
  's.replace("if err != nil || !r.Enabled {", "if err != nil {")' $app -run TestAFormatCanBeTurnedOffOrLimitedToAGroup
mutate "a bundle with a wrong signature is accepted" internal/exchange/bundlein.go \
  's.replace("|| !public.Verify(signature.ContextBundle, raw, sig)", "|| len(sig) == 0")' $app -run TestOneChangedByteStopsABundle
mutate "a changed file in a bundle is accepted" internal/exchange/bundlein.go \
  's.replace("hex.EncodeToString(sum.Sum(nil)) != e.SHA256", "hex.EncodeToString(sum.Sum(nil)) == \"\"")' $app -run TestOneChangedByteStopsABundle
mutate "an unknown signer is trusted" internal/exchange/bundlein.go \
  's.replace("return apperr.Conflict(\"unknown_signer\", \"Enter the fingerprint of the instance this bundle comes from.\")", "return nil")' $app -run TestAnUnknownSignerNeedsAFingerprint
mutate "an unmatched restriction opens a page" internal/exchange/bundlein.go \
  's.replace("subjectType, subject = permissions.SubjectUser, in.c.UserID\n", "if !ok {\n\t\t\t\tcontinue\n\t\t\t}\n")' $app -run TestAnUnmatchedRestrictionStaysClosed
mutate "a bundle skips a page it cannot see" internal/exchange/bundle.go \
  's.replace("if hidden > 0 {", "if hidden < 0 {")' $app -run TestABundleStopsOnAPageThePersonCannotSee
mutate "undo removes an edited page" internal/exchange/import.go \
  's.replace("p.current_version <> i.version\n", "false\n")' $app -run TestUndoNeverRemovesSomeonesEdit
mutate "anyone can see an import" internal/exchange/import.go \
  's.replace("FROM import_runs WHERE id = $1 AND created_by = $2`, id, c.UserID", "FROM import_runs WHERE id = $1 AND $2::uuid IS NOT NULL`, id, c.UserID")' $app -run TestOnlyTheOwnerSeesAnImport
mutate "a script in imported HTML survives" internal/exchange/htmlimport.go \
  's.replace("atom.Script: true, ", "")' $app -run TestHTMLThroughTheAllowListKeepsNoScript
# The importer of a space backup from Confluence (spec 119, wave CI1): the archive is hostile.
mutate "a row of a Confluence table grows without a limit" internal/exchange/confluence_csv.go \
  's.replace("if g.read-g.cr.InputOffset() > g.limit {", "if false {")' ./internal/exchange/ -run TestARowLargerThanTheLimitStopsTheTable
mutate "a Confluence archive unpacks without a limit" internal/exchange/confluence_csv.go \
  's.replace("c.budget.left -= int64(n)", "c.budget.left -= 0")' ./internal/exchange/ -run TestAGzipBombInATableStopsAtTheLimit
mutate "a Confluence archive with too many entries is read" internal/exchange/confluence_index.go \
  's.replace("if len(zr.File) > maxEntries {", "if false {")' ./internal/exchange/ -run TestAConfluenceZipWithTooManyEntriesIsRefused
mutate "a climbing path in a Confluence archive is listed" internal/exchange/confluence_index.go \
  's.replace("if clean, ok := cleanEntryName(f.Name); ok {\n\t\t\tout[clean] = f\n\t\t}", "out[f.Name] = f")' ./internal/exchange/ -run TestAClimbingPathInAConfluenceZipIsNeverRead
mutate "an unmatched Confluence restriction is dropped" internal/exchange/confluence_plan.go \
  's.replace("} else {\n\t\t\t\tp.counts.unmatched++\n\t\t\t}", "} else {\n\t\t\t\tcontinue\n\t\t\t}")' ./internal/exchange/ -run TestAnUnmatchedRestrictionBecomesTheImporter
mutate "a Confluence page restricted without subjects opens" internal/exchange/confluence_index.go \
  's.replace("x.addRestriction(content, cfRestriction{kind: restrictionKind(state)})", "_ = content")' ./internal/exchange/ -run TestARestrictionStateWithoutSubjectsKeepsThePageClosed
mutate "a Confluence grant to comment gives Editor" internal/exchange/confluence_plan.go \
  's.replace("template, maps := spaceTemplates[g.permission]", "template, maps := firstOf(spaceTemplates[g.permission], permissions.TemplateEditor), true")' ./internal/exchange/ -run TestSpaceGrantsGoToMatchedSubjectsAtMostEditor
mutate "a script in a Confluence body survives" internal/exchange/confluence_storage.go \
  's.replace("\"script\": true, ", "")' ./internal/exchange/ -run TestScriptsAndScriptLinksNeverComeIn
mutate "a Confluence import that goes on writes a page twice" internal/exchange/confluence.go \
  's.replace("if work.done[plan.page.ID] {", "if false {")' $app -run TestAnImportThatStoppedGoesOnWithoutDoubles
mutate "a Confluence folder that holds pages flattens the tree" internal/exchange/confluence_index.go \
  's.replace("\tx.adoptParents()\n", "")' ./internal/exchange/ -run 'TestAnItemOfAnotherKindThatHoldsPagesComesInAsAPageWithANote|TestAFolderComesInAsAFolderAlsoWhenNothingHangsBelowIt'
mutate "a Confluence report counts by any text of the archive" internal/exchange/confluence_storage.go \
  's.replace("countName(r.out.notes, reportKey(name))", "countName(r.out.notes, name)")' ./internal/exchange/ -run TestTheReportNamesMacrosAndStatesOnlyInTheProductsOwnWords
# The people step and the new tables of wave CI1b (spec 119): an account is a person only when an
# administrator says so, and a backup cannot grow what is stored.
mutate "a Confluence mapping is set by anyone" internal/exchange/confluence_people.go \
  's.replace("\tif err := s.requireAdministrator(ctx, c); err != nil {\n\t\treturn in, err", "\tif false {\n\t\treturn in, nil")' ./internal/exchange/ -run TestChoicesOfAConfluenceImportNeedAnAdministratorInTheModule
mutate "a Confluence mapping is read by anyone" internal/exchange/confluence_people.go \
  's.replace("\tif run.Kind == KindConfluence {\n\t\tif err := s.requireAdministrator", "\tif false {\n\t\tif err := s.requireAdministrator")' ./internal/exchange/ -run TestTheStoredChoicesOfAConfluenceImportAreForAnAdministrator
mutate "an account is matched to a person who cannot sign in" internal/exchange/confluence_people.go \
  's.replace("if len(active) != len(list) {", "if len(active) < 0 {")' $app -run TestOnlyActivePeopleCanBeMatchedToAnAccount
mutate "a restriction names a person who was made inactive after the mapping" internal/exchange/confluence_people.go \
  's.replace("\t\tif active[to] {\n\t\t\tout[account] = to", "\t\tif active[to] || true {\n\t\t\tout[account] = to")' $app -run TestAPersonMadeInactiveAfterTheMatchGetsNoRestrictionAndTheRunStillEnds
mutate "a display name carries markup" internal/exchange/confluence_people.go \
  's.replace(" || strings.ContainsAny(name, \"<>\")", "")' ./internal/exchange/ -run TestANameWithMarkupOrWithoutWordsIsRefused
mutate "any number of accounts are matched" internal/exchange/confluence_people.go \
  's.replace("if len(accounts) > maxMappedAccounts {", "if false {")' ./internal/exchange/ -run TestTooManyMatchedAccountsAreRefused
mutate "any number of names are given" internal/exchange/confluence_people.go \
  's.replace("if len(in) > maxMappedAccounts {", "if false {")' ./internal/exchange/ -run TestTooManyNamesAreRefused
mutate "the accounts a backup holds are not bounded" internal/exchange/confluence_people.go \
  's.replace(" || len(s.by) >= maxTrackedAccounts {", " {")' ./internal/exchange/ -run TestTheAccountsTheListHoldsAreBoundedWhateverTheBackupHolds
mutate "an account of the backup is listed past the limit" internal/exchange/confluence_people.go \
  's.replace("if len(all) > maxListedAccounts {", "if false {")' ./internal/exchange/ -run TestTheListOfAccountsIsLimitedAndTheRestIsCounted
mutate "a Jira site may be any address" internal/exchange/confluence_jira.go \
  's.replace("u.Scheme != \"http\" && u.Scheme != \"https\" || ", "")' ./internal/exchange/ -run TestOnlyAWebAddressWithoutAUserOrAQueryIsAJiraSite
mutate "a Jira address may carry a user" internal/exchange/confluence_jira.go \
  's.replace("return u.User == nil && ", "return ")' ./internal/exchange/ -run TestOnlyAWebAddressWithoutAUserOrAQueryIsAJiraSite
mutate "any text is taken for a Jira issue key" internal/exchange/confluence_jira.go \
  's.replace("name == \"jira\" && issueKey.MatchString(key)", "name == \"jira\" && key != \"\"")' ./internal/exchange/ -run TestAJiraKeyThatIsNoKeyIsNeverTakenAsOne
mutate "a table of the new kind is read without a limit" internal/exchange/confluence_tables.go \
  's.replace("if e.rows[table] >= limit {", "if false {")' ./internal/exchange/ -run TestAValueOfTheNewTablesIsCutAndATableHoldsAtMostSoManyRows
mutate "a count of the report grows with the backup" internal/exchange/confluence_tables.go \
  's.replace("if _, known := counts[name]; !known && len(counts) >= maxCountedKeys {", "if false {")' ./internal/exchange/ -run TestPropertiesAreCountedByANameThatCannotGrowTheReport
mutate "an imported task that is long overdue sends a reminder" internal/pages/imported.go \
  's.replace("return tasks.SettleOverdue(ctx, tx, in.ID)", "return nil")' $app -run TestAnImportedTaskThatIsOverdueIsNeverRemindedOf
mutate "a restriction closes no page in the count" internal/exchange/confluence_plan.go \
  's.replace("\t\tp.counts.closedPages++\n", "")' ./internal/exchange/ -run TestAnUnmappedAccountClosesThePageToTheImporterAndIsCounted
# The review of wave CI1b (spec 119, D32 to D36): what a backup cannot grow, who an account is,
# which group holds what, and who may set the choices.
mutate "a property row past the limit is kept" internal/exchange/confluence_tables.go \
  's.replace("if !x.extras.room(tableProperties, maxExtraRows) {", "if false {")' ./internal/exchange/ -run TestARowOfThePropertiesTableThatIsPastItsLimitKeepsNothing
mutate "a link row past the limit is counted" internal/exchange/confluence_tables.go \
  's.replace("if !x.extras.room(tableLinks, maxExtraRows) {", "if false {")' ./internal/exchange/ -run TestARowOfTheLinksTableThatIsPastItsLimitIsNotCounted
mutate "a task row past the limit is kept" internal/exchange/confluence_tables.go \
  's.replace("if !x.extras.room(tableInlineTasks, maxExtraRows) {", "if false {")' ./internal/exchange/ -run TestARowOfTheTaskTableThatIsPastItsLimitIsNotKept
mutate "the name of a property is not cut" internal/exchange/confluence_tables.go \
  's.replace("strings.TrimSpace(cell(r.text(\"propertyname\")))", "strings.TrimSpace(r.text(\"propertyname\"))")' ./internal/exchange/ -run TestAValueAndANameOfThePropertiesTableAreCut
mutate "the space of a link is not cut" internal/exchange/confluence_tables.go \
  's.replace("strings.TrimSpace(cell(r.text(\"destspacekey\")))", "strings.TrimSpace(r.text(\"destspacekey\"))")' ./internal/exchange/ -run TestTheSpaceOfALinkIsCut
mutate "the status of a task is not cut" internal/exchange/confluence_tables.go \
  's.replace("strings.TrimSpace(cell(r.text(\"task_status\")))", "strings.TrimSpace(r.text(\"task_status\"))")' ./internal/exchange/ -run TestTheStatusOfATaskIsCutAndItsAssigneeNeverIs
mutate "a cell is not cut at its limit" internal/exchange/confluence_tables.go \
  's.replace("if len(s) > maxCellBytes {", "if false {")' ./internal/exchange/ -run 'TestAValueOfTheNewTablesIsCutAndATableHoldsAtMostSoManyRows|TestAValueAndANameOfThePropertiesTableAreCut'
mutate "a row past the limit of a table fails the import" internal/exchange/confluence_csv.go \
  's.replace("count.Over++", "count.Skipped++")' ./internal/exchange/ -run TestRowsPastTheLimitOfATableAreCountedAndStayOutWithoutFailingTheImport
mutate "a key that is no text or too long names someone" internal/exchange/confluence_index.go \
  's.replace("if len(key) > maxAccountKeyBytes || !utf8.ValidString(key) {", "if false && (len(key) > maxAccountKeyBytes || !utf8.ValidString(key)) {")' ./internal/exchange/ -run TestAKeyThatIsNoTextOrTooLongNamesNobody
mutate "the directory of user_mapping grows without a limit" internal/exchange/confluence_people.go \
  's.replace("x.extras.room(tableUsers, maxDirectoryRows)", "true")' ./internal/exchange/ -run TestTheDirectoryOfUserMappingKeepsAtMostSoManyRowsAndNamesNothingTooLong
mutate "a user key met again replaces its first row" internal/exchange/confluence_people.go \
  's.replace("if _, seen := d.byUserKey[userKey]; seen || userKey == \"\" {", "if userKey == \"\" {")' ./internal/exchange/ -run TestARepeatedUserKeyKeepsItsFirstRow
mutate "a name two people share names one of them" internal/exchange/confluence_people.go \
  's.replace("\t\tnames[lower] = \"\"\n\t\treturn\n", "\t\treturn\n")' ./internal/exchange/ -run TestANameThatTwoPeopleShareNamesNeitherOfThem
mutate "an account that is no text is listed" internal/exchange/confluence_people.go \
  's.replace("if !listable(account) || len(s.by)", "if len(s.by)")' ./internal/exchange/ -run TestAnAccountThatIsNoTextIsNeverListedAndNeverTakenForAnother
mutate "the accounts left out count each meeting" internal/exchange/confluence_people.go \
  's.replace("s.missed[strings.Clone(account)] = struct{}{}", "s.missed[strings.Clone(account)+string(rune(len(s.missed)))] = struct{}{}")' ./internal/exchange/ -run 'TestTheAccountsTheListHoldsAreBoundedWhateverTheBackupHolds|TestTheListOfAccountsIsLimitedAndTheRestIsCounted'
mutate "the accounts left out are not bounded" internal/exchange/confluence_people.go \
  's.replace("if len(s.missed) < maxTrackedAccounts {", "if true {")' ./internal/exchange/ -run TestTheAccountsTheListHoldsAreBoundedWhateverTheBackupHolds
mutate "a direction mark stays in a display name" internal/exchange/confluence_people.go \
  's.replace("strings.TrimSpace(plaintext.WithoutDirectionMarks(raw))", "strings.TrimSpace(func(r string) string { _ = plaintext.WithoutDirectionMarks(r); return r }(raw))")' ./internal/exchange/ -run TestMarksOfDirectionAreStrippedFromANameAndNothingElseIsChanged
mutate "a control character stays in a display name" internal/exchange/confluence_people.go \
  's.replace("unicode.IsControl(r) || ", "")' ./internal/exchange/ -run TestANameWithNothingToSeeOrNoLetterIsRefused
mutate "an invisible character stays in a display name" internal/exchange/confluence_people.go \
  's.replace("unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co)", "false")' ./internal/exchange/ -run TestANameWithNothingToSeeOrNoLetterIsRefused
mutate "a display name without a letter is taken" internal/exchange/confluence_people.go \
  's.replace("hasLetter = hasLetter || unicode.IsLetter(r)", "hasLetter = true")' ./internal/exchange/ -run TestANameWithNothingToSeeOrNoLetterIsRefused
mutate "an account that is not in the backup is taken" internal/exchange/confluence_people.go \
  's.replace("if known != nil && !known[key] {", "if false {")' ./internal/exchange/ -run TestAnAccountOfTheBackupIsRefusedWithASentenceThatSaysSo
mutate "an account key that is too long is taken" internal/exchange/confluence_people.go \
  's.replace("if key == \"\" || !listable(key) {", "if key == \"\" {")' ./internal/exchange/ -run TestAnAccountThatIsNotInTheBackupIsRefusedWhenTheReportListsAccounts
mutate "a person and a name both apply to one account" internal/exchange/confluence_plan.go \
  's.replace("if _, isPerson := p.people[account]; isPerson {", "if false {")' ./internal/exchange/ -run TestAPersonMatchedHereNeverGetsAGivenNameToo
mutate "a restriction of an unmatched user is dropped" internal/exchange/confluence_plan.go \
  's.replace("plan.subject = id\n\t\t\t} else {\n\t\t\t\tp.counts.unmatched++\n\t\t\t}", "plan.subject = id\n\t\t\t} else {\n\t\t\t\tcontinue\n\t\t\t}")' ./internal/exchange/ -run TestAnAccountOfAUserAloneIsClosedToTheImporterAndCounted
mutate "a group is confirmed that does not exist" internal/exchange/confluence_groups.go \
  's.replace("\t\tif exist[id] {\n\t\t\tout[strings.ToLower(key)] = id", "\t\tif exist[id] || true {\n\t\t\tout[strings.ToLower(key)] = id")' $app -run TestAConfirmedGroupThatIsGoneBeforeTheRunGetsNothingAndItsPageStaysClosed
mutate "a group that does not exist can be confirmed" internal/exchange/confluence_groups.go \
  's.replace("\t\tif !exist[id] {\n\t\t\treturn nil, apperr.Invalid", "\t\tif !exist[id] && false {\n\t\t\treturn nil, apperr.Invalid")' $app -run TestAnUnknownOrMissingGroupCannotBeConfirmed
mutate "a group that is not in the backup can be confirmed" internal/exchange/confluence_groups.go \
  's.replace("if known != nil && !known[key] {", "if false {")' ./internal/exchange/ -run TestGroupsConfirmedAreCheckedBeforeAnyLookup
mutate "a group name of any length can be confirmed" internal/exchange/confluence_groups.go \
  's.replace("len(key) > maxCellBytes || ", "")' ./internal/exchange/ -run TestGroupsConfirmedAreCheckedBeforeAnyLookup
mutate "any number of groups are confirmed" internal/exchange/confluence_groups.go \
  's.replace("if len(in) > maxMappedGroups {", "if false {")' ./internal/exchange/ -run TestTooManyGroupsAreRefused
mutate "a group is offered that nobody made here" internal/exchange/confluence_groups.go \
  's.replace("if here, ok := p.suggest[key]; ok {", "if here, ok := p.suggest[key]; ok || true {")' $app -run TestAGroupOfTheBackupIsOfferedByItsNameAndNeverMatchedBySayingSo
mutate "a group is shown as confirmed when it is not" internal/exchange/confluence_groups.go \
  's.replace("_, row.Confirmed = p.groups[key]", "row.Confirmed = true")' ./internal/exchange/ -run TestTheGroupsOfTheReport
mutate "the restrictions of a group are not counted" internal/exchange/confluence_plan.go \
  's.replace("\t\t\tp.countGroupRestriction(r.group)\n", "")' ./internal/exchange/ -run TestTheGroupsOfTheReport
mutate "a grant that gives nothing is counted for a group" internal/exchange/confluence_groups.go \
  's.replace("if _, grants := spaceTemplates[g.permission]; g.group == \"\" || g.everyone || !grants {", "if g.group == \"\" || g.everyone {")' ./internal/exchange/ -run TestTheGroupsOfTheReport
mutate "the groups a backup names are not bounded" internal/exchange/confluence_groups.go \
  's.replace("if len(p.groupUse) >= maxTrackedGroups {", "if false {")' ./internal/exchange/ -run TestTheGroupsAnUnconfirmedRestrictionNamesAreBoundedWhateverTheBackupHolds
mutate "the list of groups is not limited" internal/exchange/confluence_groups.go \
  's.replace("if len(list) > maxListedGroups {", "if false {")' ./internal/exchange/ -run TestTheListOfGroupsIsLimitedAndTheRestIsCounted
mutate "the choices of groups are lost when only the key changes" internal/exchange/confluence_people.go \
  's.replace("if in.Groups != nil {\n\t\tstored.Groups = in.Groups", "if false {\n\t\tstored.Groups = in.Groups")' $app -run TestChoicesOfGroupsStayWhenOnlyTheKeyChangesAndGoWhenCleared
mutate "the choices of a run that has started are written" internal/exchange/bundlein.go \
  's.replace("if !mappable(locked) {", "if false {")' $app -run TestTheChoicesAreReadAgainWithTheRunLocked
mutate "the choices are read again without the run locked" internal/exchange/bundlein.go \
  's.replace(" AND created_by = $2 FOR UPDATE`", " AND created_by = $2`")' $app -run TestTheChoicesAreReadAgainWithTheRunLocked
mutate "a finished run keeps who its people were" internal/exchange/import.go \
  's.replace("people_map = CASE WHEN $2 = $4 OR $8 THEN \x27{}\x27::jsonb ELSE people_map END", "people_map = people_map")' $app -run TestAFinishedRunKeepsTheCountsOfThePeopleAndNotWhoTheyAre
mutate "a run that failed loses its choices" internal/exchange/import.go \
  's.replace("CASE WHEN $2 = $4 OR $8 THEN", "CASE WHEN true THEN")' $app -run TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo
mutate "an abandoned run keeps who its people were" internal/exchange/import.go \
  's.replace("object_key = \x27\x27, people_map = \x27{}\x27,", "object_key = \x27\x27,")' $app -run TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo
mutate "an abandoned run keeps the list of its accounts" internal/exchange/import.go \
  's.replace(" #- \x27{confluence,accounts}\x27 #- \x27{confluence,groups}\x27", "")' $app -run TestTheChoicesOfARunThatStoppedStayToGoOnAndThoseOfAnAbandonedRunGo
mutate "the result of the read job lists the accounts" internal/exchange/confluence.go \
  's.replaceAll("return withoutAccounts(result)", "return result")' $app -run TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt
mutate "a person who is no administrator now reads the accounts" internal/exchange/import.go \
  's.replace("if !ok {\n\t\t// A copy of the report", "if !ok && false {\n\t\t// A copy of the report")' $app -run TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt
mutate "a token without admin:read reads the accounts" internal/httpapi/handlers_exchange.go \
  's.replace("p.ViaToken && !p.Holds(scopeAdminContentRead) {", "p.ViaToken && !p.Holds(scopeAdminContentRead) && false {")' $app -run TestWhoTheAccountsAreIsKeptOutOfJobsAndAwayFromWhoMayNotReadIt
mutate "the choices of an import are read without an administrator at the route" internal/httpapi/handlers_exchange.go \
  's.replace("GET /api/v1/imports/{id}/mapping\", admin,", "GET /api/v1/imports/{id}/mapping\", me,")' $app -run TestTheChoicesOfAnImportNeedAnAdministratorAtTheRoute
mutate "the choices of an import are set without an administrator at the route" internal/httpapi/handlers_exchange.go \
  's.replace("PUT /api/v1/imports/{id}/mapping\", admin,", "PUT /api/v1/imports/{id}/mapping\", me,")' $app -run TestTheChoicesOfAnImportNeedAnAdministratorAtTheRoute
mutate "the choices are set with a scope of content" internal/httpapi/scopes.go \
  's.replace(/("PUT \/api\/v1\/imports\/\{id\}\/mapping":\s+)"admin\.content:write"/, "$1\"import:write\"")' $app -run TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport
mutate "the choices are read with a scope of content" internal/httpapi/scopes.go \
  's.replace(/("GET \/api\/v1\/imports\/\{id\}\/mapping":\s+)"admin\.content:read"/, "$1\"import:read\"")' $app -run TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport
mutate "an assistant sets the choices without asking" internal/httpapi/approvals.go \
  's.replace("\t\"PUT /api/v1/imports/{id}/mapping\": true,\n", "")' $app -run TestAnAssistantAsksBeforeItSetsTheChoicesOrRunsAConfluenceImport
mutate "an assistant runs an import without asking" internal/httpapi/approvals.go \
  's.replace("\t\"POST /api/v1/imports/{id}/run\":    true,\n", "")' $app -run TestAnAssistantAsksBeforeItSetsTheChoicesOrRunsAConfluenceImport
mutate "a token that holds no administration scope runs a backup" internal/httpapi/handlers_exchange.go \
  's.replace("if run.Kind != exchange.KindConfluence && run.Kind != exchange.KindBundle {", "if run.Kind != exchange.KindBundle || true {")' $app -run TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport
mutate "a token needs an administration scope to run any import" internal/httpapi/handlers_exchange.go \
  's.replace("if run.Kind != exchange.KindConfluence && run.Kind != exchange.KindBundle {", "if run.Kind != exchange.KindBundle && false {")' $app -run TestAnEditorsTokenStillRunsAMarkdownImport
mutate "a token runs a backup whatever it holds" internal/httpapi/handlers_exchange.go \
  's.replace("if !p.ViaToken || p.Holds(scopeAdminContentWrite) {", "if true {")' $app -run TestATokenWithoutAnAdministrationScopeNeitherSetsNorRunsTheChoicesOfAConfluenceImport
mutate "a body past the limit is answered as invalid" internal/httpapi/json.go \
  's.replace("return errBodyTooLarge", "return errBadJSON")' $app -run TestAMappingPastTheBodyLimitIsTooLargeNotInvalid
# Wave CI1c (spec 119, D40 to D45): the lists never reach beyond their space or show more than the
# macro asked for, and counting a report again costs the import nothing.
mutate "a list of labels reaches beyond its space" internal/exchange/confluence_reports.go \
  's.replace("\"labels\": query.include, \"this_space\": true, ", "\"labels\": query.include, ")' ./internal/exchange/ -run TestNoReportOfThisWaveReachesBeyondThisSpaceOrWritesWhatNothingReads
mutate "a report of tasks reaches beyond its space" internal/exchange/confluence_reports.go \
  's.replace("settings := map[string]any{\"this_space\": true}", "settings := map[string]any{}")' ./internal/exchange/ -run TestNoReportOfThisWaveReachesBeyondThisSpaceOrWritesWhatNothingReads
mutate "a space that is not this one is taken for it" internal/exchange/confluence_reports.go \
  's.replace("return r.links.spaceKey != \"\" && strings.EqualFold(word, r.links.spaceKey)", "return true")' ./internal/exchange/ -run TestAContentByLabelListTakesTheSpaceOfTheBackupAndNoOther
mutate "labels that must all be there are listed as any" internal/exchange/confluence_reports.go \
  's.replace(" || strings.EqualFold(operator, \"and\") && len(plain) > 1", "")' ./internal/exchange/ -run TestAContentByLabelListThatCannotBeKeptExactlyStaysANote
mutate "one required label with others is listed as any" internal/exchange/confluence_reports.go \
  's.replace("if len(required) > 0 && (len(required) > 1 || len(plain) > 0) ||", "if false ||")' ./internal/exchange/ -run TestAContentByLabelListThatCannotBeKeptExactlyStaysANote
mutate "a parameter nobody read is ignored" internal/exchange/confluence_reports.go \
  's.replace("if value != \"\" && !slices.Contains(known, name) {", "if value != \"\" && !slices.Contains(known, name) && false {")' ./internal/exchange/ -run 'TestAContentByLabelListThatCannotBeKeptExactlyStaysANote|TestATasksReportThatNamesAnotherPersonPlaceOrDateStaysANote'
mutate "a report of tasks of another place is taken for this space" internal/exchange/confluence_reports.go \
  's.replace("return r.namesOnlyThisSpace(m.params[\"spaceandpage\"])", "return true")' ./internal/exchange/ -run TestATasksReportThatNamesAnotherPersonPlaceOrDateStaysANote
mutate "two clauses of labels are listed as one" internal/exchange/confluence_reports.go \
  's.replace("return q.contentQuery, q.groups == 1", "return q.contentQuery, q.groups >= 1")' ./internal/exchange/ -run TestAQueryOfSimpleClausesIsReadAndAnyOtherIsNotCarried
mutate "a space that is left out is read as the space" internal/exchange/confluence_reports.go \
  's.replace("if op != \"=\" && op != \"in\" {", "if false {")' ./internal/exchange/ -run TestAQueryOfSimpleClausesIsReadAndAnyOtherIsNotCarried
mutate "an AND inside quotes cuts a query" internal/exchange/confluence_reports.go \
  's.replace("i >= skipTo && quote == 0 && isSpace", "i >= skipTo && isSpace")' ./internal/exchange/ -run TestAWordAndInsideAQuotedLabelDoesNotSplitTheQuery
mutate "anyone counts a report again" internal/exchange/confluence_recount.go \
  's.replace("if err := s.requireAdministrator(ctx, c); err != nil {", "if err := s.requireAdministrator(ctx, c); err != nil && false {")' ./internal/exchange/ -run TestCountingTheReportAgainNeedsAnAdministratorInTheModule
mutate "a run that is not ready is counted again" internal/exchange/confluence_recount.go \
  's.replace("(run.State == importReady || stuck)", "(run.State == importReady || stuck || true)")' ./internal/exchange/ -run TestOnlyAReadyImportFromConfluenceWithItsUploadAndReportIsCounted
mutate "a report of someone else's import is counted again" internal/exchange/confluence_recount.go \
  's.replace("FROM import_runs WHERE id = $1 AND created_by = $2 FOR UPDATE`, id, c.UserID", "FROM import_runs WHERE id = $1 AND $2::uuid IS NOT NULL FOR UPDATE`, id, c.UserID")' $app -run TestCountingAgainNeedsAnAdministratorWhoMadeTheImport
mutate "the choices change while the report is counted" internal/exchange/confluence_recount.go \
  's.replace("run.ID, importReading, run.JobID); err != nil {", "run.ID, importReady, run.JobID); err != nil {")' $app -run TestCountingAgainIsOnlyForARunThatIsReady
mutate "a count that ends late writes over the run" internal/exchange/import.go \
  's.replace("WHERE id = $1 AND state = $6", "WHERE id = $1")' $app -run TestACountThatEndsAfterTheRunMovedOnChangesNothing
mutate "a count lengthens the life of the accounts it lists" internal/exchange/import.go \
  's.replace("COALESCE(finished_at, now())", "now()")' $app -run TestACountDoesNotLengthenTheLifeOfTheReport
mutate "a count that fails costs the report and the upload" internal/exchange/confluence.go \
  's.replace("if isRecount(run) {", "if false {")' $app -run TestACountThatFailsKeepsTheReportTheAccountsAndTheUpload
mutate "counting again needs no administration scope" internal/httpapi/scopes.go \
  's.replace(/("POST \/api\/v1\/imports\/\{id\}\/recount":\s+)"admin\.content:write"/, "$1\"import:write\"")' $app -run TestCountingAgainNeedsAnAdministratorWhoMadeTheImport
# Wave CI1c, second pass: a parameter that reads as less than it said, a list that a block cuts,
# a query with a space of its own, and a count that is lost.
mutate "a parameter that names an element stands for one not given" internal/exchange/confluence_reports.go \
  's.replace("if len(m.unreadable) > 0 {", "if false {")' ./internal/exchange/ -run TestAParameterThatNamesAnElementAndHoldsNoWordsMakesTheMacroANote
mutate "a parameter that was cut is read as it stands" internal/exchange/confluence_storage.go \
  's.replace("RuneCountInString(value) > maxParameterRunes", "RuneCountInString(value) > 2*maxParameterRunes")' ./internal/exchange/ -run TestAParameterThatWasCutMakesTheMacroANote
mutate "a space or a person beside words is not seen" internal/exchange/confluence_storage.go \
  's.replace("case descend(param, \"ri:space\", 0) != nil, descend(param, \"ri:user\", 0) != nil:", "case false:")' ./internal/exchange/ -run TestAParameterThatNamesAnElementAndHoldsNoWordsMakesTheMacroANote
mutate "an element and no words reads as not given" internal/exchange/confluence_storage.go \
  's.replace("func(c *xnode) bool { return c.name != \"\" })", "func(c *xnode) bool { return false })")' ./internal/exchange/ -run TestAParameterThatNamesAnElementAndHoldsNoWordsMakesTheMacroANote
mutate "a block cuts the labels of a list unseen" internal/exchange/confluence_reports.go \
  's.replace("if isList && !slices.Equal(list, keptList(kept[key])) {", "if isList && !slices.Equal(list, keptList(kept[key])) && false {")' ./internal/exchange/ -run TestALabelThatTheBlockWouldCutMakesTheMacroANote
mutate "a run of spaces is looked at from each space" internal/exchange/confluence_reports.go \
  's.replace("isSpace && !afterSpace {", "isSpace && (!afterSpace || true) {")' ./internal/exchange/ -run TestCuttingAQueryTakesTimeInStepWithItsLengthNotItsSquare
mutate "a query with a space of its own is read" internal/exchange/confluence_reports.go \
  's.replace("if !hasOnlyQuerySpaces(cql) {", "if false {")' ./internal/exchange/ -run TestAQueryWithASpaceOfItsOwnIsNotCarried
mutate "a run whose count was lost is counted again while it waits" internal/exchange/confluence_recount.go \
  's.replace("stuck := run.State == importReading && !readJobIsLive", "stuck := run.State == importReading")' ./internal/exchange/ -run TestARunThatReadsIsCountedAgainOnlyWhenNoJobReadsIt
mutate "a run whose count was lost is never counted again" internal/exchange/confluence_recount.go \
  's.replace("stuck := run.State == importReading && !readJobIsLive", "stuck := false")' ./internal/exchange/ -run TestARunThatReadsIsCountedAgainOnlyWhenNoJobReadsIt
mutate "a count that fails again stacks its warning" internal/exchange/confluence_recount.go \
  's.replace(" && !slices.Contains(earlier.Warnings, countFailed)", " && !slices.Contains(earlier.Warnings, \"\")")' $app -run TestACountThatFailsAgainAndAgainSaysSoOnceAndLeavesTheRunReady
mutate "a run that is ready carries the reason of a failure" internal/exchange/import.go \
  's.replace("ok && state != importReady {", "ok {")' ./internal/exchange/ -run TestOnlyARunThatEndsWithoutItsReportIsGivenTheReasonOfItsError
mutate "a count that was lost is never cleared" internal/exchange/import.go \
  's.replace("OR state = $5 AND kind = $4", "OR false AND kind = $4")' $app -run TestACountThatWasLostIsClearedWithItsUploadAfterTheLifetimeOfTheReport
mutate "a count that is under way is cleared under its job" internal/exchange/import.go \
  's.replace("AND payload->>\x27run_id\x27 = import_runs.id::text)", "AND false)")' $app -run TestACountThatIsStillWaitingIsNeitherClearedNorStartedTwice
mutate "an external relationship is followed" internal/office/read.go \
  's.replace("if !ok || rel.external {", "if !ok {")' ./internal/office/ -run TestReadDOCXNeverFollowsAnExternalImage
# The package rules of an OpenDocument file (wave OD1): LibreOffice refuses a file that breaks them.
mutate "the mimetype of an ODT gets a data descriptor" internal/office/odt.go \
  's.replace("head, err := zw.CreateRaw(&zip.FileHeader{", "head, err := zw.CreateHeader(&zip.FileHeader{")' ./internal/office/ -run TestODTStartsWithAPlainMimetypeEntry
mutate "the mimetype of an ODT is compressed" internal/office/odt.go \
  's.replace("Method:             zip.Store,", "Method:             zip.Deflate,")' ./internal/office/ -run TestODTStartsWithAPlainMimetypeEntry
mutate "the mimetype of an ODT is not the first entry" internal/office/odt.go \
  's.replace("\tif err := writeMimetype(zw); err != nil {\n\t\treturn err\n\t}\n\tmanifest", "\tmanifest").replace("\treturn zw.Close()\n}", "\tif err := writeMimetype(zw); err != nil {\n\t\treturn err\n\t}\n\treturn zw.Close()\n}")' ./internal/office/ -run TestODTStartsWithAPlainMimetypeEntry
mutate "an ODT picture is missing from the manifest" internal/office/odt.go \
  's.replace("for name, kind := range d.types {", "for name, kind := range map[string]string{} {")' ./internal/office/ -run TestODTManifestListsEveryFileInThePackage
mutate "the manifest of an ODT gives the package no version" internal/office/odt.go \
  's.replace("manifest:full-path=\"/\" manifest:version=\"` + odfVersion + `\" ", "manifest:full-path=\"/\" ")' ./internal/office/ -run TestODTManifestGivesThePackageItsTypeAndVersion
mutate "the content of an ODT claims an older OpenDocument" internal/office/odt.go \
  's.replace("office:version=\"` + odfVersion + `\"", "office:version=\"1.2\"")' ./internal/office/ -run TestODTContentDeclaresTheOpenDocumentNamespacesAndVersion
mutate "an ODT puts a table inside a list item" internal/office/odt.go \
  's.replace("func (d *odtWriter) inGrid() bool { return d.inList == 0 }", "func (d *odtWriter) inGrid() bool { return d.inList >= 0 }")' ./internal/office/ -run TestODTMatchesTheOpenDocumentSchema
mutate "a restricted page can be public" internal/sites/rule.go \
  's.replace("AND NOT EXISTS (SELECT 1 FROM page_tree t JOIN page_restrictions r ON r.page_id = t.ancestor_id AND r.kind = '"'"'view'"'"'\n\t\t\tWHERE t.descendant_id = p.id)", "")' $app -run TestARestrictedPageCannotBeChosen
mutate "an event does not reach the public rule" internal/sites/rule.go \
  's.replace("if slices.Contains(eventsThatCanHide, m.Type) {", "if slices.Contains(eventsThatCanHide, m.Type+\"x\") {")' $app -run TestEveryEventThatCanHideAPageTakesItOffTheSite
mutate "a removed version stays public" internal/sites/rule.go \
  's.replace("if len(allowed) == len(shown) && !gone {", "if len(allowed) == len(shown) && (!gone || true) {")' $app -run TestRemovingTheShownVersionTakesItOffTheSite
mutate "a photo keeps its metadata" internal/sites/build.go \
  's.replace("cleaned, ok := withoutMetadata(data, ext)", "cleaned, ok := data, true")' $app -run TestOnlyShownFilesGoAlongAndPhotosLoseTheirMetadata
mutate "the scrub is off" internal/sites/build.go \
  's.replace("if err := s.scrub(ctx, dir); err != nil {\n\t\t_ = os.RemoveAll(dir)", "if err := error(nil); err != nil {\n\t\t_ = os.RemoveAll(dir)")' $app -run TestTheScrubStopsABuildAndKeepsTheOldSite
mutate "a mention prints a name on a site" internal/sites/build.go \
  's.replace("if !b.v.ShowNames {\n\t\toptions.Mention", "if false {\n\t\toptions.Mention")' $app -run TestAMentionIsNeutralUnlessTheSiteShowsNames
mutate "a public link survives a restriction" internal/sites/links.go \
  's.replace("if allowed[l.page] && !gone {", "if true || (allowed[l.page] && !gone) {")' $app -run TestARestrictionWithdrawsAPublicLinkAtOnce
mutate "a block shows a hidden page" internal/blocks/lists.go \
  's.replace("JOIN perm_visible_pages($1, $21) v ON v.page_id = p.id\n\tJOIN spaces s ON s.id = p.space_id\n\tLEFT JOIN users u ON u.id = p.updated_by\n\tLEFT JOIN page_tree t", "JOIN (SELECT $1::uuid AS u, $21::uuid[] AS c) v ON true\n\tJOIN spaces s ON s.id = p.space_id\n\tLEFT JOIN users u ON u.id = p.updated_by\n\tLEFT JOIN page_tree t")' $app -run TestNoBlockShowsAHiddenPage
mutate "an include skips the check at a level" internal/blocks/reuse.go \
  's.replace("if ok, err := r.visible(ctx, in.Page); !ok {\n\t\treturn nil, nil, err\n\t}\n", "")' $app -run TestIncludesCheckEveryLevelAndStopOnALoop
mutate "an include has no depth limit" internal/blocks/reuse.go \
  's.replace("if depth > maxDepth {", "if false {")' $app -run TestIncludesCheckEveryLevelAndStopOnALoop
mutate "an include runs in a loop" internal/blocks/reuse.go \
  's.replace("if seen[in.Page] {", "if false {")' $app -run TestIncludesCheckEveryLevelAndStopOnALoop
mutate "HTML passes as a video" internal/httpapi/handlers_content.go \
  's.replace("attachments.IsMedia(a.ContentType)", "true")' $app -run TestAnHTMLFileNamedMp4StaysADownload
mutate "anyone reads the storage of a space" internal/attachments/versions.go \
  's.replace("if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceAdminister); err != nil {\n\t\treturn Usage{}, err\n\t}\n", "")' $app -run TestFilesNeverLeakAcrossARestriction
mutate "an editor removes an old version" internal/attachments/versions.go \
  's.replace("permissions.AttachmentDeleteAny", "permissions.AttachmentAdd")' $app -run TestFileVersionsCanBeRestoredAndRemovedByThoseWhoMay
mutate "the drawing service shares our origin" internal/config/config.go \
  's.replace("if public != nil && strings.EqualFold(u.Scheme, public.Scheme)", "if false && strings.EqualFold(u.Scheme, public.Scheme)")' ./internal/config/ -run TestTheDrawingServiceIsOptionalAndNeverOurOwnOrigin
mutate "any address may be framed" internal/webui/webui.go \
  's.replace("frames += \" \" + drawingOrigin", "frames += \" *\"")' ./internal/webui/ -run TestOnlyOurViewersAndTheDrawingServiceMayBeFramed
mutate "a viewer may reach our origin" internal/webui/webui.go \
  's.replace("sandbox allow-scripts allow-downloads", "sandbox allow-scripts allow-downloads allow-same-origin")' ./internal/webui/ -run TestAViewerRunsInASandboxThatCannotReachTheSession
mutate "the whole app may run WebAssembly" internal/webui/webui.go \
  's.replace("return \"default-src \x27none\x27; script-src \x27self\x27; style-src", "return \"default-src \x27none\x27; script-src \x27self\x27 \x27wasm-unsafe-eval\x27; style-src")' ./internal/webui/ -run TestOnlyTheViewersGetTheLoosePolicy
mutate "a normal page holds a sheet" internal/pages/kinds.go \
  's.replace("if kind != KindDatabase && document.HasSheet(doc) {", "if false {")' $app -run TestADocumentMustFitItsKind
mutate "a database holds anything" internal/pages/kinds.go \
  's.replace("if kind == KindDatabase && !document.IsSheetDocument(doc) {", "if false {")' $app -run TestADocumentMustFitItsKind
mutate "a link cell skips the link gate" internal/document/sheet.go \
  's.replace("href, err := SafeHref(s)", "href, err := s, error(nil)")' ./internal/document/ -run TestASheetThatBreaksARuleIsRefused
mutate_web "a CSV cell may start a formula" src/components/sheet/csv.ts \
  's.replace("DANGEROUS_START.test(value) && !PLAIN_NUMBER.test(value)", "false")' src/components/sheet/sheet.test.ts
mutate_web "a formula leaves in a CSV" src/components/sheet/csv.ts \
  's.replace("csvField(read(r, c))", "csvField(sheet.rows[r]?.cells[sheet.columns[c]?.id ?? \"\"] ?? \"\")")' src/components/sheet/sheet.test.ts
mutate "the policy blocks video and audio" internal/webui/webui.go \
  's.replace("media-src \x27self\x27; ", "")' ./internal/webui/ -run TestVideoAndAudioFromOurOwnOriginMayPlay
# The editor's schema is the allow-list of pasted HTML (wave PS1).
mutate_web "a pasted image link may run code" src/components/editor/attachments.tsx \
  's.replace("parseHTML: (el: HTMLElement) => safeAddressOrNull(el.getAttribute(\x27data-href\x27)),", "parseHTML: (el: HTMLElement) => el.getAttribute(\x27data-href\x27),")' src/components/editor/paste-schema.test.ts
mutate_web "a pasted spotlight button may run code" src/components/editor/blocks.tsx \
  's.replace("parseHTML: (el: HTMLElement) => safeAddressOrNull(el.getAttribute(\x27data-button_href\x27)),", "parseHTML: (el: HTMLElement) => el.getAttribute(\x27data-button_href\x27),")' src/components/editor/paste-schema.test.ts
mutate_web "an address read from HTML is never checked" src/components/editor/shared-clean.ts \
  's.replace("return isSafeAddress(value) ? value : null;", "return value;")' src/components/editor/paste-schema.test.ts
mutate_web "a pasted link in the header or footer may run code" src/components/header-footer-field.tsx \
  's.replace("isAllowedUri: (url) => noteLink(url).kind !== \x27refused\x27,", "isAllowedUri: () => true,")' src/components/editor/paste-schema.test.ts

mutate "names survive a stricter mode" internal/analytics/analytics.go \
  's.replace("if v.Mode != ModeNames {", "if len(v.Mode) < 0 {")' $app -run TestLeavingNameModeDeletesNamesForGoodAndIsAudited
mutate "a report shows a hidden page" internal/analytics/reports.go \
  's.replace("FROM pages pg JOIN perm_visible_pages($1, $6) v ON v.page_id = pg.id\n\t\tWHERE pg.space_id = $2 AND pg.status = \x27published\x27\n\t\tORDER BY 8", "FROM pages pg, (SELECT $1::uuid, $6::uuid[]) v\n\t\tWHERE pg.space_id = $2 AND pg.status = \x27published\x27\n\t\tORDER BY 8")' $app -run TestReportsLeaveOutHiddenPages
mutate "own views are counted" internal/analytics/analytics.go \
  's.replace("|| f.owner == c.UserID {", "{")' $app -run TestOwnPageIsNotCountedAndAPersonCountsOncePerHalfHour
mutate "a rule skips the check of its account" internal/automation/run.go \
  's.replace("identity.Caller{UserID: r.rule.AccountID,", "identity.Caller{UserID: r.rule.OwnerID,")' $app -run TestARuleCannotDoMoreThanItsAccount
mutate "a rule triggers itself" internal/automation/match.go \
  's.replace("case slices.Contains(rc.Chain, r.ID):", "case len(rc.Chain) < 0:")' $app -run TestARuleCannotTriggerItself
mutate "a chain runs on" internal/automation/match.go \
  's.replace("case len(rc.Chain) >= maxChain:", "case len(rc.Chain) < 0:")' $app -run TestAChainOfRulesStopsAtFive
mutate "a redirect is followed" internal/outward/outward.go \
  's.replace("CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },", "")' ./internal/outward/ -run TestARedirectIsNotFollowed
mutate "a private address is allowed" internal/outward/outward.go \
  's.replace("return isPublic(a) || (o.AllowPrivate", "return a.IsValid() || (o.AllowPrivate")' ./internal/outward/ -run TestAConnectionToAPrivateAddressIsRefusedAtConnectTime
mutate "a delivery goes unsigned" internal/webhooks/webhooks.go \
  's.replace("\"webhook-signature\": signature", "\"webhook-signature\": \"\"+signature[:0]")' $app -run TestAWebhookIsSignedAndHoldsNoText
mutate "a hook token is not checked" internal/automation/match.go \
  's.replace("WHERE token_hash = $1\", hashToken(token)", "WHERE token_hash <> $1\", hashToken(token)")' $app -run TestAnIncomingHookNeedsItsToken
mutate "a scope is not checked" internal/httpapi/credentials.go \
  's.replace("if a.scope != identity.ScopeAny && !p.Holds(a.scope) {", "if a.scope != identity.ScopeAny && len(p.Scopes) < 0 {")' $app -run TestAScopeLimitsATokenAndATokenNeverExceedsItsOwner
mutate "a CSV cell goes unguarded" internal/csvout/csvout.go \
  's.replace("safe[i] = Cell(c)", "safe[i] = c")' ./internal/csvout/ -run TestRowsAreGuardedAndQuoted
mutate "a message reaches someone who cannot see the page" internal/automation/actions.go \
  's.replace("if !allowed {\n\t\t\tcontinue", "if !allowed && len(people) < 0 {\n\t\t\tcontinue")' $app -run TestAMessageReachesNobodyWhoCannotSeeEveryPageItRefersTo
# Values of a rule (spec 121, wave AU7): a value of something the account may not see is never filled in,
# and a placeholder that does not exist is a problem beside its field, not a blank.
mutate "an editors-only comment is read by an account that may not edit" internal/comments/rule.go \
  's.replace("if err := s.visible(ctx, s.pool, c, v); err != nil {", "if err := s.visible(ctx, s.pool, c, v); err != nil \x26\x26 len(v.Body) < 0 {")' $app -run TestAnEditorsOnlyCommentIsNeverFilledInForAnAccountThatMayNotEdit
mutate "a person is named to an account that may not see them" internal/automation/values_load.go \
  's.replace("\tif !seen {\n\t\treturn \"\", \"\", errNoValue", "\tif !seen \x26\x26 len(l.used) < 0 {\n\t\treturn \"\", \"\", errNoValue")' $app -run TestAPersonIsNamedOnlyToAnAccountThatMaySeeThem
mutate "a refusal of a module fails the step instead of leaving the value out" internal/automation/values_load.go \
  's.replace("ok \x26\x26 (e.Code == apperr.NotFound().Code || e.Code == apperr.Forbidden().Code) {", "ok \x26\x26 len(e.Code) < 0 {")' $app -run TestAnEditorsOnlyCommentIsNeverFilledInForAnAccountThatMayNotEdit
mutate "a step with a value left out still runs" internal/automation/actions.go \
  's.replace("if errors.Is(err, errNoValue) ||", "if errors.Is(err, errNoValue) \x26\x26 len(a.Type) < 0 ||")' $app -run TestAnEditorsOnlyCommentIsNeverFilledInForAnAccountThatMayNotEdit
mutate "a placeholder that does not exist is no problem" internal/automation/values.go \
  's.replace("case !exists:", "case !exists \x26\x26 len(name) < 0:")' $app -run TestAValueThatDoesNotExistIsAProblemBesideItsField
mutate "a value that nothing gives at that step is no problem" internal/automation/values.go \
  's.replace("case !look.canUse(v, s.action):", "case !look.canUse(v, s.action) \x26\x26 len(name) < 0:")' $app -run TestAValueNothingGivesAtThatStepIsAProblemToo
mutate "a rule on with a placeholder that does not exist still runs" internal/automation/service.go \
  's.replace("out := append(r.Definition.Problems(), r.Definition.valueProblems(r.SpaceID != nil)...)", "out := r.Definition.Problems()")' $app -run TestARuleThatWasOnWithAValueThatDoesNotExistStopsAndSaysSo
mutate "a long text is not cut" internal/automation/values.go \
  's.replace("if len(runes) <= maxValueRunes {", "if len(runes) <= maxValueRunes*100 {")' $app -run TestAValueIsCutAtAThousandWords
mutate "a task is read by an account that may not see its page" internal/tasks/rule.go \
  's.replace("\t\tJOIN perm_visible_pages($2, $3) vis", "\t\tLEFT JOIN perm_visible_pages($2, $3) vis")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "a file is read by an account that may not see its page" internal/attachments/rule.go \
  's.replace("return s.viewable(ctx, c, id)", "return Attachment{}, nil")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "a space is read by an account that may not see it" internal/spaces/rule.go \
  's.replace("permissions.SpaceView); err != nil {", "permissions.SpaceView); err != nil \x26\x26 id == uuid.Nil {")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "the newest label is read by an account that may not see the page" internal/pages/labels.go \
  's.replace("if err := s.requireReadable(ctx, c, pageID); err != nil {", "if err := s.requireReadable(ctx, c, pageID); err != nil \x26\x26 pageID == uuid.Nil {")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "a page is read by an account that may not see it" internal/pages/rule.go \
  's.replace("if err := s.requireReadable(ctx, c, id); err != nil {\n\t\treturn RuleView{}, err", "if err := s.requireReadable(ctx, c, id); err != nil \x26\x26 id == uuid.Nil {\n\t\treturn RuleView{}, err")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "the text of a page is read by an account that may not see it" internal/pages/rule.go \
  's.replace("if err := s.requireReadable(ctx, c, id); err != nil {\n\t\treturn nil, err", "if err := s.requireReadable(ctx, c, id); err != nil \x26\x26 id == uuid.Nil {\n\t\treturn nil, err")' $app -run TestTheReadersOfARuleGiveNothingToAnAccountThatMayNotSeeTheThing
mutate "a comment in the trash is given to a rule" internal/comments/rule.go \
  's.replace("if v.trashed || v.purged {", "if v.purged {")' $app -run TestACommentThatWasRemovedIsNotGivenToARule
mutate "a comment that was purged is given to a rule" internal/comments/rule.go \
  's.replace("if v.trashed || v.purged {", "if v.trashed {")' $app -run TestACommentThatWasRemovedIsNotGivenToARule
mutate "a word for editors goes to someone who may not edit" internal/automation/actions.go \
  's.replace("if m.audience.editorsOnly {", "if m.audience.editorsOnly \x26\x26 len(m.values) < 0 {")' $app -run TestAnEditorsOnlyWordIsSentOnlyToThoseWhoMayEdit
mutate "a word for editors goes into a comment" internal/automation/actions.go \
  's.replace("|| audience.editorsOnly \x26\x26 !isMessage(a.Type) {", "|| audience.editorsOnly \x26\x26 !isMessage(a.Type) \x26\x26 len(a.Type) < 0 {")' $app -run TestAnEditorsOnlyWordNeverGoesIntoAComment
mutate "a person is named in a message to someone who may not see them" internal/automation/actions.go \
  's.replace("if err != nil || !seen {", "if err != nil || !seen \x26\x26 len(m.values) < 0 {")' $app -run TestAPersonIsNamedInAMessageOnlyToThoseWhoMaySeeThem
mutate "the label after a lookup is the label of the page found" internal/automation/values_load.go \
  's.replace("labelled := l.r.context.PageID", "labelled := l.page")' $app -run TestTheLabelAfterALookupIsTheLabelOfThePageThatWasLabelled
mutate "a value outside a text of a webhook body is no problem" internal/automation/values.go \
  's.replace("if !inText[m[0]] \x26\x26", "if !inText[m[0]] \x26\x26 len(name) < 0 \x26\x26")' ./internal/automation/ -run TestAValueOutsideATextOfAWebhookBodyIsAProblem
# One picker, one source (spec 121 D67, D68): the conditions are offered the values they read, and a step
# inside a For each step is judged at its place inside it, with the page of each item.
mutate "a condition is offered every value of a step" internal/automation/values.go \
  's.replace("d.conditionOutlook(-1, inSpace).values(true)", "d.conditionOutlook(-1, inSpace).values(false)")' ./internal/automation/ -run TestTheConditionsOfARuleAreOfferedTheValuesTheTriggerAndTheRuleGive
mutate "a step inside a For each step is not offered the page of the item" internal/automation/values.go \
  's.replace("have: d.baseSubjects(inSpace) | subjectPage, item: whereStep(s.index), hook:", "have: d.baseSubjects(inSpace), item: whereStep(s.index), hook:")' ./internal/automation/ -run TestTheStepsOfAForEachStepAreOfferedThePageOfEachItem
mutate "the page of an item is said to come from the trigger" internal/automation/values.go \
  's.replace("case v.needs == subjectPage \x26\x26 o.item != \"\":", "case v.needs == subjectPage \x26\x26 len(o.item) < 0:")' ./internal/automation/ -run TestTheStepsOfAForEachStepAreOfferedThePageOfEachItem
mutate "the conditions of a For each step have no list of values" internal/automation/values.go \
  's.replace("if s.action.Type == ActForEach \x26\x26 !s.inArm {", "if false {")' ./internal/automation/ -run TestTheStepsOfAForEachStepAreOfferedThePageOfEachItem
mutate "a problem inside a For each step is placed at the For each step" internal/automation/values.go \
  's.replace("p := Problem{Step: s.index, Where: s.where, Kind: kindInput, Field: field, Value: name}", "p := Problem{Step: s.index, Where: whereStep(s.index), Kind: kindInput, Field: field, Value: name}")' ./internal/automation/ -run TestAValueInsideAForEachStepIsJudgedAtItsPlaceInside
mutate "a value inside a For each step is not judged" internal/automation/values.go \
  's.replace("\td.walkSteps(func(s stepAt) {\n\t\tlook := d.outlookAt(s, inSpace)", "\td.walkSteps(func(s stepAt) {\n\t\tif s.inArm {\n\t\t\treturn\n\t\t}\n\t\tlook := d.outlookAt(s, inSpace)")' ./internal/automation/ -run TestAValueInsideAForEachStepIsJudgedAtItsPlaceInside
mutate "a call skips the list of hosts" internal/outward/outward.go \
  's.replace("if !allowed {", "if !allowed && len(address) < 0 {")' $app -run '^TestAnEventWebhookForAHostNobodyAllowedIsRefused$'
mutate "an event about a lost page is sent" internal/webhooks/webhooks.go \
  's.replace("if !allowed.Allowed {", "if !allowed.Allowed && len(data) < 0 {")' $app -run TestAPageTheOwnerLostIsNotSent
mutate "a reader joins the shared document" internal/collab/collab.go \
  's.replace("pageID, permissions.PageEdit, uuid.Nil)", "pageID, permissions.ActionPageView, uuid.Nil)")' $app -run TestOnlySomeoneWhoMayEditCanConnect
mutate "a stored document skips the gate" internal/collab/collab.go \
  's.replace("if err != nil {\n\t\treturn fmt.Errorf(\"%w: %v\", ErrRefused, err)", "if err != nil \x26\x26 len(in.State) < 0 {\n\t\treturn fmt.Errorf(\"%w: %v\", ErrRefused, err)")' $app -run TestAHostileDocumentIsNotStored
mutate "the service token is not checked" internal/httpapi/handlers_collab.go \
  's.replace("if !found || !s.deps.Collab.TrustsToken(token) {", "if !found && !s.deps.Collab.TrustsToken(token) {")' $app -run TestTheServiceRoutesNeedTheToken
mutate "a socket comes from another site" internal/httpapi/handlers_collab.go \
  's.replace("if r.Header.Get(\"Origin\") != origin {", "if r.Header.Get(\"Origin\") != origin && len(origin) < 0 {")' $app -run TestASocketFromAnotherSiteIsRefused
mutate "the service is not told of a change of rights" internal/collab/collab.go \
  's.replace("|| strings.HasPrefix(eventType, \"restriction.\")", "")' $app -run TestAChangeOfRightsMakesTheServiceCheckAgain
mutate "a failed event comes back for ever" internal/queue/queue.go \
  's.replace("if tries <= len(q.retryWaits) {", "if tries > 0 {").replace("q.retryWaits[tries-1]", "q.retryWaits[0]")' ./internal/queue/ -run TestABadEventStopsComingBackAndIsHandedOver
mutate "a replay needs no administrator" internal/httpapi/handlers_console.go \
  's.replace("\"POST /api/v1/admin/event-failures/{id}/replay\", SessionOnly(admin)", "\"POST /api/v1/admin/event-failures/{id}/replay\", Authenticated()")' $app -run TestAnEventGivenUpOnIsShownAndCanBeReplayed
mutate "metrics take any token" internal/httpapi/handlers_metrics.go \
  's.replace("if !found || !sameSecret(token, configured) {", "if !found && !sameSecret(token, configured) {")' $app -run TestMetricsNeedTheRightToken
mutate "metrics exist without a token" internal/httpapi/handlers_metrics.go \
  's.replace("if configured == \"\" {", "if configured == \"never\" {")' $app -run TestMetricsDoNotExistWithoutAToken
mutate "a file is shared with other caches" internal/httpapi/handlers_content.go \
  's.replace("\"private, no-cache\"", "\"public, max-age=3600\"")' $app -run TestAFileAnswersNotModifiedButStillChecksAccess
mutate_web "an old browser copy of a shared document stays" src/personal.ts \
  's.replace("name.startsWith(PERSONAL_PREFIX) && name.includes(SHARED_PART)", "name.startsWith(PERSONAL_PREFIX) && name.includes(\"never\")")' src/personal.test.ts
mutate_web "the mark of old unsaved shared typing stays" src/personal.ts \
  's.replace("key.includes(OLD_UNSAVED_SHARED_PART))", "key.includes(\"never\"))")' src/personal.test.ts
mutate_web "unsaved work goes at logout" src/personal.ts \
  's.replace(" && !key.includes(UNSAVED_PART))\n    .forEach", ")\n    .forEach")' src/personal.test.ts
mutate "a move skips add on the target" internal/attachments/moves.go \
  's.replace("c.UserID, target, permissions.AttachmentAdd, uuid.Nil); err != nil {\n\t\t\treturn err", "c.UserID, target, permissions.ActionPageView, uuid.Nil); err != nil {\n\t\t\treturn err")' $app -run TestMovingAFileNeedsDeleteOnTheSourceAndAddOnTheTarget
mutate "a copy skips add on the target" internal/attachments/moves.go \
  's.replace("c.UserID, target, permissions.AttachmentAdd, uuid.Nil); err != nil {\n\t\treturn Attachment{}, err", "c.UserID, target, permissions.ActionPageView, uuid.Nil); err != nil {\n\t\treturn Attachment{}, err")' $app -run TestACopyDoesNotTellWhatAPageItMayNotChangeHolds
mutate "a move overwrites a file with the same name" internal/attachments/moves.go \
  's.replace("if taken {\n\t\t\treturn errNameTaken()", "if taken && len(a.Filename) < 0 {\n\t\t\treturn errNameTaken()")' $app -run TestAMoveDoesNotOverwriteAFileWithTheSameName
mutate "a blocked type looks at the name only" internal/attachments/kinds.go \
  's.replace("found := []string{extension, detectedExtensions[contentType]}", "found := []string{extension}")' $app -run TestABlockedFileTypeIsRefusedByNameAndByContent
mutate "a program named as a picture gets through" internal/attachments/kinds.go \
  's.replace("if bytes.HasPrefix(head, windowsProgramMark) {", "if bytes.HasPrefix(head, windowsProgramMark) && len(name) < 0 {")' $app -run TestABlockedFileTypeIsRefusedByNameAndByContent
mutate "a rename gets around a blocked type" internal/attachments/versions.go \
  's.replace("if isBlocked(blocked, name, \"\", nil) {", "if isBlocked(blocked, name, \"\", nil) && len(name) < 0 {")' $app -run TestRenamingCannotGetAroundABlockedType
mutate "a hidden page counts as reachable" internal/pages/details.go \
  's.replace("SELECT v.page_id FROM perm_visible_pages($1, $3) v WHERE v.page_id = ANY($2)", "SELECT p.id FROM pages p WHERE $1::uuid IS NOT NULL AND ($3::uuid[] IS NULL OR true) AND p.id = ANY($2) AND p.status = \x27published\x27")' $app -run TestAHiddenPageAndADeletedPageLookTheSameToAReader
mutate "the document format is open to strangers" internal/httpapi/handlers_organising.go \
  's.replace("\"GET /api/v1/document/format\", me,", "\"GET /api/v1/document/format\", Public,")' $app -run TestTheDocumentFormatIsReadableThroughTheAPI
mutate "pasted Markdown has no limit" internal/httpapi/handlers_organising.go \
  's.replace("if len(in.Markdown) > maxPastedMarkdown {", "if len(in.Markdown) > maxPastedMarkdown && len(in.Markdown) < 0 {")' $app -run TestPastedMarkdownHasALimit
mutate "a text file goes to the office helper" internal/httpapi/handlers_files.go \
  's.replace("if !attachments.IsOffice(a.Filename) || !s.deps.Exchange.OfficeAvailable() {", "if !s.deps.Exchange.OfficeAvailable() {")' $app -run TestAnOfficeFileOpensAsPDFThroughTheHelper
mutate "the office helper hears the file name" internal/exchange/office.go \
  's.replace("officeDocumentName+path.Ext(filename)", "filename+path.Ext(filename)")' $app -run TestAnOfficeFileOpensAsPDFThroughTheHelper
mutate "a converted file loses its locked headers" internal/httpapi/handlers_files.go \
  's.replace("h.Set(\"Content-Security-Policy\", \"default-src \x27none\x27; sandbox\")\n\t\th.Set(\"X-Content-Type-Options\", \"nosniff\")\n\t\th.Set(\"Cache-Control\", \"private, no-cache\")\n\t\th.Set(\"ETag\", tag)\n\t\th.Set(\"Content-Type\", \"application/octet-stream\")\n\t\th.Set(\"Content-Disposition\", attachmentHeader(a.Filename+\".pdf\"))", "h.Set(\"Content-Disposition\", attachmentHeader(a.Filename+\".pdf\"))")' $app -run TestAnOfficeFileOpensAsPDFThroughTheHelper
mutate "a member without the role asks for an invitation" internal/sharing/invitations.go \
  's.replace("if !mayInvite {\n\t\t\treturn errMayNotInvite", "if !mayInvite \x26\x26 len(in.Email) < 0 {\n\t\t\treturn errMayNotInvite")' $app -run TestInvitationMatrix
mutate "a space manager without the role asks for a guest" internal/sharing/invitations.go \
  's.replace("if err := s.requireGlobal(ctx, c, identity.PermInvitePeople); err != nil {\n\t\treturn uuid.Nil, err", "if err := s.requireGlobal(ctx, c, identity.PermInvitePeople); err != nil \x26\x26 len(in.Email) < 0 {\n\t\treturn uuid.Nil, err")' $app -run TestASpaceManagerOnlyAsksForAGuest
mutate "a space manager invites a guest without approval" internal/sharing/invitations.go \
  's.replace("\tif administrator {\n\t\tlink, err := s.identity.Invite(", "\tif administrator || len(email) >= 0 {\n\t\tlink, err := s.identity.Invite(")' $app -run TestASpaceManagerOnlyAsksForAGuest
mutate "asking sends the invitation at once" internal/sharing/invitations.go \
  's.replace("return recordInvitation(ctx, tx, c, \"invitation.requested\", r)", "if _, err := s.identity.InviteWithin(ctx, tx, c, identity.NewInvitation{Email: address, Type: identity.TypeGuest, SpaceID: \x26r.spaceID}); err != nil {\n\t\treturn err\n\t}\n\treturn recordInvitation(ctx, tx, c, \"invitation.requested\", r)")' $app -run TestAskingForAnInvitationSendsNothing
mutate "someone who is no administrator answers" internal/sharing/invitations.go \
  's.replace("if err := s.requireGlobal(ctx, c, identity.PermAdministrator); err != nil {\n\t\treturn \"\", err", "if err := s.requireGlobal(ctx, c, identity.PermAdministrator); err != nil \x26\x26 len(reason) < 0 {\n\t\treturn \"\", err")' $app -run TestInvitationMatrix
mutate "someone who is no administrator lists requests" internal/sharing/invitations.go \
  's.replace("if err := s.requireGlobal(ctx, c, identity.PermAdministrator); err != nil {\n\t\treturn nil, err", "if err := s.requireGlobal(ctx, c, identity.PermAdministrator); err != nil \x26\x26 c.System != \"\" {\n\t\treturn nil, err")' $app -run TestInvitationMatrix
mutate "a refused invitation is approved after all" internal/sharing/invitations.go \
  's.replace("if status != invitationWaiting {", "if status != invitationWaiting \x26\x26 status == \"\" {")' $app -run TestARefusalSendsNothingAndStays
mutate "an answer needs no reason" internal/sharing/invitations.go \
  's.replace("if reason == \"\" || !utf8.ValidString(reason)", "if !utf8.ValidString(reason)")' $app -run TestAnAnswerNeedsAReason
mutate "an approval goes through after the role is lost" internal/sharing/invitations.go \
  's.replace("if !mayInvite {\n\t\t\treturn apperr.Conflict(\"requester_lost_role\"", "if !mayInvite \x26\x26 r.email == \"\" {\n\t\t\treturn apperr.Conflict(\"requester_lost_role\"")' $app -run TestApprovalFailsWhenTheRequesterLostTheRole
mutate "an approval goes through while invitations are off" internal/sharing/invitations.go \
  's.replace("r, err := lockWaitingInvitation(ctx, tx, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif err := s.requireInvitationsOn(ctx, tx); err != nil {\n\t\t\treturn err\n\t\t}", "r, err := lockWaitingInvitation(ctx, tx, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}")' $app -run TestRequestsWaitOnlyWhileInvitationsAreOn
mutate "the invitation makes a member, not a guest" internal/sharing/invitations.go \
  's.replace("identity.NewInvitation{Email: r.email, Type: identity.TypeGuest, SpaceID: \x26r.spaceID})\n\t\treturn err", "identity.NewInvitation{Email: r.email, Type: identity.TypeMember, SpaceID: \x26r.spaceID})\n\t\treturn err")' $app -run TestAnApprovedInvitationGoesThroughTheQueueWithoutTheContent
mutate "the requester never hears the answer" internal/sharing/invitations.go \
  's.replace("return s.notify.Deliver(ctx, tx, notify.Row{UserID: r.requester,", "return s.notify.Deliver(ctx, tx, notify.Row{UserID: c.UserID,")' $app -run TestTheRequesterHearsTheAnswerAndTheReason
mutate "the console shows the page title" internal/sharing/invitations.go \
  's.replace("SELECT r.id, r.email, u.display_name, r.space_id, sp.name, r.note, r.created_at\n\t\tFROM invitation_requests r\n\t\tJOIN users u ON u.id = r.requester_id", "SELECT r.id, r.email, u.display_name, r.space_id, sp.name, r.note || (SELECT title FROM pages WHERE id = r.page_id), r.created_at\n\t\tFROM invitation_requests r\n\t\tJOIN users u ON u.id = r.requester_id")' $app -run TestTheConsoleShowsTheSpaceAndNeverThePage
mutate "two answers on a page share a line" internal/notify/notify.go \
  's.replace("if r.Type == TypeInvitationAnswer || r.PageID == uuid.Nil {", "if r.Type == \"\" || r.PageID == uuid.Nil {")' $app -run TestTheRequesterHearsTheAnswerAndTheReason
mutate "link facts show a hidden page" internal/pages/links.go \
  's.replace("JOIN perm_visible_pages($1, $3) v ON v.page_id = p.id\n\t\tJOIN spaces sp", "JOIN perm_visible_pages($1, $3) v ON true\n\t\tJOIN spaces sp")' $app -run TestLinkFactsLeaveOutWhatTheReaderMayNotSee
mutate "a placeholder leads to a page the reader may not see" internal/pages/links.go \
  's.replace("JOIN perm_visible_pages($1, $3) v ON v.page_id = h.target_id", "JOIN perm_visible_pages($1, $3) v ON true")' $app -run TestAPlaceholderOnlyLeadsToAPageTheReaderMaySee
mutate "following a placeholder needs no right to create" internal/pages/links.go \
  's.replace("if err := s.checkParent(ctx, tx, c, placement{spaceID: p.SpaceID, parent: source, kind: KindPage}); err != nil {", "if err := s.checkParent(ctx, tx, c, placement{spaceID: p.SpaceID, parent: source, kind: KindPage}); err != nil \x26\x26 title == \"\" {")' $app -run TestFollowingAPlaceholderNeedsTheRightToCreate
mutate "following gives the id of a page someone may not see" internal/pages/links.go \
  's.replace("return s.requireStarted(ctx, tx, c, *target)", "return nil")' $app -run TestSomeoneWhoCannotSeeTheStartedPageGetsAConflict
mutate "any title on a page can be followed" internal/pages/links.go \
  's.replace("if errors.Is(err, pgx.ErrNoRows) {\n\t\t\treturn apperr.NotFound()\n\t\t}\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif target != nil {", "if err != nil \x26\x26 !errors.Is(err, pgx.ErrNoRows) {\n\t\t\treturn err\n\t\t}\n\t\tif target != nil {")' $app -run TestOnlyAPlaceholderOnThePageCanBeFollowed
mutate "the placeholder list shows a hidden page" internal/pages/links.go \
  's.replace("JOIN pages p ON p.id = h.source_id `+refJoins(\"$4\")+`", "JOIN pages p ON p.id = h.source_id JOIN spaces s ON s.id = p.space_id CROSS JOIN (SELECT $1::uuid, $4::uuid[]) AS caller")' $app -run TestThePlaceholderListSkipsAPageTheAdministratorMayNotSee
mutate "an export names a hidden page" internal/pages/links.go \
  's.replace("facts, err := s.LinkFacts(ctx, c, document.LinkedPages(doc))", "facts, err := s.LinkFacts(ctx, identity.Caller{UserID: s.anyOwner(ctx, doc)}, document.LinkedPages(doc))\n\t_ = c").concat("\nfunc (s *Service) anyOwner(ctx context.Context, doc document.Node) uuid.UUID {\n\tvar id uuid.UUID\n\tfor _, p := range document.LinkedPages(doc) {\n\t\t_ = s.pool.QueryRow(ctx, \"SELECT created_by FROM pages WHERE id = $1\", p).Scan(\x26id)\n\t}\n\treturn id\n}\n")' $app -run TestAnExportNamesOnlyWhatTheExporterMaySee
mutate "resolving keeps the id of a hidden page" internal/document/links.go \
  's.replace("return Node{Type: TypeText, Text: LinkedPageWords}", "return Node{Type: TypeText, Text: id.String()}")' ./internal/document/
mutate "a site names a page that is not on it" internal/sites/build.go \
  's.replace("if _, ok := b.links[id]; !ok {\n\t\treturn \"\", false\n\t}\n\tfor _, p := range b.list {\n\t\tif p.page.ID == id {\n\t\t\treturn p.page.Title, true\n\t\t}\n\t}\n\treturn \"\", false", "var title string\n\t_ = b.s.pool.QueryRow(context.Background(), \"SELECT title FROM pages WHERE id = $1\", id).Scan(\x26title)\n\treturn title, true")' $app -run TestALinkThatFollowsItsPageNamesOnlyPagesOnTheSite
mutate "a linked title is stored in the search index" internal/document/document.go \
  's.replace("\tTypePlaceholderLink: {own: \"title\"},\n", "\tTypePlaceholderLink: {own: \"title\"},\n\tTypePageLink: {own: \"page_id\"},\n")' ./internal/document/
mutate "a fragment may hold markup" internal/document/links.go \
  's.replace("len(fragment) <= maxFragmentBytes \x26\x26 fragmentPattern.MatchString(fragment)", "fragment != \"\"")' ./internal/document/
mutate "a table may stay inside a table" internal/document/document.go \
  's.replace("\tliftNestedTables(\x26n, false)\n", "")' ./internal/document/
mutate "one version of a file skips the check" internal/attachments/versions.go \
  's.replace("if err := s.perms.RequirePage(ctx, s.pool, c.UserID, a.PageID, permissions.ActionPageView, uuid.Nil); err != nil {\n\t\treturn a, false, err\n\t}\n\tp, err := s.pinsFor", "p, err := s.pinsFor")' $app -run TestOneVersionOfAFileHasItsOwnAddressThatGivesNoAccess
mutate "a reader changes the labels of a file" internal/attachments/details.go \
  's.replace("return a, s.perms.RequirePage(ctx, tx, c.UserID, a.PageID, permissions.AttachmentAdd, uuid.Nil)", "return a, nil")' $app -run TestFileLabelsFollowTheRulesOfLabels
mutate "a file label gets around the fixed list" internal/attachments/details.go \
  's.replace("if refused {", "if refused \x26\x26 raw == \"\" {")' $app -run TestFileLabelsFollowTheRulesOfLabels
mutate "search finds a page by the label of a trashed file" internal/search/words.go \
  's.replace("fa.status = \x27active\x27 AND ", "")' $app -run TestSearchFindsAPageByTheLabelOfItsFileAndOnlyWhatMayBeSeen
mutate "a filter alone finds a page by the label of a trashed file" internal/search/search.go \
  's.replace("fa.status = \x27active\x27 AND ", "")' $app -run TestSearchFindsAPageByTheLabelOfItsFileAndOnlyWhatMayBeSeen
mutate "the Files screen shows what is hidden" internal/attachments/versions.go \
  's.replace("JOIN perm_visible_pages($1, NULL) vp ON vp.page_id = a.page_id", "JOIN (SELECT $1::uuid AS u) vp ON true")' $app -run TestTheFilesScreenFiltersAndOffersOnlyWhatMayBeSeen
mutate "anyone deletes files in bulk" internal/attachments/details.go \
  's.replace("permissions.SpaceAdminister); err != nil {\n\t\treturn Outcome{}, err", "permissions.SpaceAdminister); err != nil \x26\x26 len(list) < 0 {\n\t\treturn Outcome{}, err")' $app -run TestBulkDeleteTakesOnlyWhatTheAdministratorMayReachInThatSpace
mutate "bulk delete ignores the page" internal/attachments/details.go \
  's.replace("err = s.perms.RequirePage(ctx, tx, c.UserID, a.PageID, permissions.ActionAttachmentDelete, a.CreatedBy)", "err = nil")' $app -run TestBulkDeleteTakesOnlyWhatTheAdministratorMayReachInThatSpace
mutate "bulk delete reaches another space" internal/attachments/details.go \
  's.replace("return a.SpaceID == spaceID", "return a.SpaceID != uuid.Nil")' $app -run TestBulkDeleteTakesOnlyWhatTheAdministratorMayReachInThatSpace
mutate "a space administrator raises their own limit" internal/httpapi/handlers_files.go \
  's.replace("SessionOnly(Permission(identity.PermAdministrator)), s.handleSpaceStorageLimit", "Object(\"space.administer\"), s.handleSpaceStorageLimit")' $app -run TestOnlyAnAdministratorSetsTheLimitOfASpace
mutate "a full space takes a moved file" internal/attachments/limits.go \
  's.replace("if limited \x26\x26 size > left {", "if limited \x26\x26 size > left \x26\x26 size < 0 {")' $app -run TestAFullSpaceRefusesEveryWayInAndLeavesNothingBehind
mutate "a blocked name comes in on a tile" internal/attachments/attachments.go \
  's.replace("[]string{current.Filename, name}", "[]string{current.Filename, name[:0]}")' $app -run TestADroppedFileCannotComeInUnderTheNameOfAnAllowedOne
mutate "clearing up takes a file of an old version" internal/attachments/details.go \
  's.replace("FROM attachment_refs r WHERE r.attachment_id = a.id)\n", "FROM attachment_refs r WHERE false AND r.attachment_id = a.id)\n")' $app -run TestOnlyFilesNothingHoldsAreOfferedForClearingUp
mutate "clearing up takes a file of a draft" internal/attachments/details.go \
  's.replace("FROM drafts d WHERE d.page_id", "FROM drafts d WHERE false AND d.page_id")' $app -run TestOnlyFilesNothingHoldsAreOfferedForClearingUp
mutate "clearing up takes a file of a comment" internal/attachments/details.go \
  's.replace("FROM comments m WHERE m.page_id", "FROM comments m WHERE false AND m.page_id")' $app -run TestOnlyFilesNothingHoldsAreOfferedForClearingUp
mutate "clearing up takes the header of a page" internal/attachments/details.go \
  's.replace("FROM pages h WHERE h.header_attachment_id", "FROM pages h WHERE false AND h.header_attachment_id")' $app -run TestOnlyFilesNothingHoldsAreOfferedForClearingUp
mutate "clearing up takes an upload on its way" internal/attachments/details.go \
  's.replace("a.created_at < now() - interval \x271 day\x27 AND NOT", "NOT")' $app -run TestOnlyFilesNothingHoldsAreOfferedForClearingUp
mutate "clearing up looks into a hidden page" internal/attachments/details.go \
  's.replace("func (s *Service) ClearUp(ctx context.Context, c identity.Caller, pageID uuid.UUID) (Outcome, error) {\n\tif err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {", "func (s *Service) ClearUp(ctx context.Context, c identity.Caller, pageID uuid.UUID) (Outcome, error) {\n\tif err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil \x26\x26 pageID == uuid.Nil {")' $app -run TestClearingUpOnlyTakesWhatThePersonMayDelete
mutate "the history of files needs no access" internal/attachments/details.go \
  's.replace("func (s *Service) Events(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]Event, error) {\n\tif err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil {", "func (s *Service) Events(ctx context.Context, c identity.Caller, pageID uuid.UUID) ([]Event, error) {\n\tif err := s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil); err != nil \x26\x26 pageID == uuid.Nil {")' $app -run TestThePageHistoryTellsWhatHappenedToItsFiles
mutate "the history names the page a file went to" internal/attachments/moves.go \
  's.replace("addEvent(ctx, tx, c, a.PageID, id, a.Filename, eventMovedAway)", "addEvent(ctx, tx, c, a.PageID, id, a.Filename+\" \"+target.String(), eventMovedAway)")' $app -run TestThePageHistoryTellsWhatHappenedToItsFiles
mutate "a label counts through a hidden page" internal/blocks/labels.go \
  's.replace("JOIN perm_visible_pages($1, $4) v ON v.page_id = l.page_id", "JOIN perm_visible_pages($1, $4) v ON true")' $app -run 'TestLabelBlocksCountOnlyWhatAReaderMaySee|TestNoNewBlockShowsAHiddenPage'
mutate "a related label reads a hidden page" internal/blocks/labels.go \
  's.replace("func relatedLabels(ctx context.Context, r reader) (Answer, error) {\n\tid := r.target()\n\tif ok, err := r.visible(ctx, id); !ok {\n\t\treturn Answer{}, err\n\t}", "func relatedLabels(ctx context.Context, r reader) (Answer, error) {\n\tid := r.target()")' $app -run TestLabelBlocksCountOnlyWhatAReaderMaySee
mutate "a file of a hidden page shows in a block" internal/blocks/files.go \
  's.replace("JOIN perm_visible_pages($1, $6) v ON v.page_id = p.id", "JOIN perm_visible_pages($1, $6) v ON true")' $app -run TestSpaceFilesWalkPastARestriction
mutate "everyone sees who watches a page" internal/blocks/people.go \
  's.replace("\tif d.Allowed {\n\t\treturn kinds, nil\n\t}", "\tif d.Allowed || len(kinds) > 0 {\n\t\treturn kinds, nil\n\t}")' $app -run TestWatchersShowOnlyToThoseWhoMaySeeThem
mutate "a comment for editors makes a contributor" internal/blocks/people.go \
  's.replace("WHERE page_id = $1 AND NOT editors_only AND NOT purged", "WHERE page_id = $1 AND NOT purged")' $app -run TestCommentsForEditorsDoNotCountForReaders
mutate "a comment for editors counts in the table" internal/blocks/people.go \
  's.replace("WHERE NOT c.editors_only AND NOT c.purged", "WHERE NOT c.purged")' $app -run TestCommentsForEditorsDoNotCountForReaders
mutate "the contribution table shows a hidden page" internal/blocks/people.go \
  's.replace("JOIN perm_visible_pages($1, $4) v ON v.page_id = t.descendant_id", "JOIN perm_visible_pages($1, $4) v ON true")' $app -run TestNoNewBlockShowsAHiddenPage
mutate "a person card goes around the directory rule" internal/blocks/people.go \
  's.replace("if errors.As(err, &refused) && refused.Kind == apperr.KindNotFound {\n\t\treturn Person{}, false, nil\n\t}", "if errors.As(err, &refused) && refused.Kind == apperr.KindNotFound {\n\t\treturn Person{ID: id, Name: \"stranger\"}, true, nil\n\t}")' $app -run TestAPersonCardShowsWhatTheDirectoryShows
mutate "popular pages show while analytics is off" internal/analytics/reports.go \
  's.replace("\tif err != nil || !st.Enabled {\n\t\treturn []LinkCount{}, err\n\t}", "\tif err != nil {\n\t\treturn []LinkCount{}, err\n\t}\n\t_ = st")' $app -run TestPopularPagesStayQuietWhileAnalyticsIsOff
mutate "popular pages count a hidden page" internal/analytics/reports.go \
  's.replace("sum(d.views)::int, pg.space_id FROM page_view_days d\n\t\tJOIN pages pg ON pg.id = d.page_id JOIN perm_visible_pages($1, $5) v ON v.page_id = pg.id", "sum(d.views)::int, pg.space_id FROM page_view_days d\n\t\tJOIN pages pg ON pg.id = d.page_id JOIN perm_visible_pages($1, $5) v ON true")' $app -run TestPopularPagesStayQuietWhileAnalyticsIsOff
mutate "a synced block offers everyone its source" internal/blocks/reuse.go \
  's.replace("source.CanEdit = d.Allowed", "source.CanEdit = d.Allowed || true")' $app -run TestASyncedBlockSaysWhetherTheReaderMayEditItsSource
mutate "a filter by text finds a hidden page" internal/blocks/lists.go \
  's.replace("JOIN perm_visible_pages($1, $21) v ON v.page_id = p.id\n\tJOIN spaces s ON s.id = p.space_id\n\tLEFT JOIN users u ON u.id = p.updated_by\n\tLEFT JOIN page_tree t", "JOIN perm_visible_pages($1, $21) v ON true\n\tJOIN spaces s ON s.id = p.space_id\n\tLEFT JOIN users u ON u.id = p.updated_by\n\tLEFT JOIN page_tree t")' $app -run TestFilterListFindsByTextPeopleAndDate
mutate "wrong passwords lock the person out everywhere" internal/httpapi/login_limits.go \
  's.replace("accountAtAddress: account + \"|\" + address}", "accountAtAddress: account}")' $app -run TestWrongPasswordsFromOneAddressDoNotLockOutThePerson
mutate "guesses from many addresses have no limit" internal/httpapi/login_limits.go \
  's.replace("\n\t\tfailures[keys.account] >= loginTriesPerAccount {", "\n\t\tfalse {")' $app -run '^TestGuessesOnOneAccountCountOnEveryNode$'
mutate "any Markdown goes to the parser" internal/document/markdown.go \
  's.replace("if tooHardToParse(source) {", "if false {")' ./internal/document -run TestTheLimitOfOneBlockIsExact
mutate "a fence grows one backtick at a time" internal/document/markdown.go \
  's.replace("fence := strings.Repeat(\"`\", longestBacktickRun(n.Text)+1)", "fence := \"`\"; for strings.Contains(n.Text, fence) { fence += \"`\" }")' ./internal/document -run TestLongRunsOfBackticksAreWrittenAsMarkdownInLinearTime
mutate "a code fence may be shorter than three backticks" internal/document/markdown.go \
  's.replace("max(3, longestBacktickRun(code)+1)", "longestBacktickRun(code)+1")' ./internal/document -run TestAFenceIsOneLongerThanTheLongestRunOfBackticks
# Spec 098, wave ML1: the mail server of the administration. Only a system administrator with a
# fresh login and a second factor changes it, the environment locks it, its password is kept
# sealed and never written to the audit, it reaches only allowed addresses, every node reads it
# again, and tests are limited.
mutate "an administrator changes the mail server" internal/httpapi/handlers_mail.go \
  's.replace("Sensitive(Permission(identity.PermSystemAdministrator)), s.handleMailServerSet", "Permission(identity.PermAdministrator), s.handleMailServerSet")' $app -run TestNobodyButASystemAdministratorChangesTheMailServer
mutate "the mail server changes without a second factor" internal/httpapi/handlers_mail.go \
  's.replace("if !s.confirmSecondFactor(w, r, in.Code) {", "if false {")' $app -run TestOnlyASystemAdministratorWithASecondFactorChangesTheMailServer
mutate "the browser overrules the environment's mail server" internal/mail/server.go \
  's.replace("\tif s.Locked() {\n\t\treturn apperr.Conflict(", "\tif false {\n\t\treturn apperr.Conflict(")' $app -run TestTheEnvironmentLocksTheMailServer
mutate "keeping the mail password drops it" internal/mail/server.go \
  's.replace("case PasswordKeep:\n\t\treturn stored, nil", "case PasswordKeep:\n\t\treturn nil, nil")' $app -run TestThePasswordIsSealedAndAuditedWithoutItsValue
mutate "the audit keeps the mail password" internal/mail/server.go \
  's.replace("settings.SafeFields{\"host\",", "settings.SafeFields{\"password\", \"host\",")' $app -run TestThePasswordIsSealedAndAuditedWithoutItsValue
mutate "a stored mail password goes over a plain connection" internal/mail/server.go \
  's.replace("if clean.TLS == config.SMTPTLSNone && sealed != nil {", "if false {")' $app -run TestAStoredPasswordIsNeverSentWithoutEncryption
mutate "a mail server on an inside address is saved" internal/mail/server.go \
  's.replace("inside = !s.stored.Outward.Allows(a)", "inside = !s.stored.Outward.Allows(a) \x26\x26 !a.IsValid()")' ./internal/mail -run TestAMailServerOnAnInsideAddressIsRefused
mutate "a stored mail server reaches any address" internal/mail/server.go \
  's.replace(", Dialer: s.stored.Outward.Dialer(smtpTimeout), Notes:", ", Notes:")' $app -run TestAStoredServerReachesOnlyAllowedAddresses
mutate "another node never reads the mail server again" internal/app/runtime.go \
  's.replace("errors.Join(connectionsErr, a.mail.Reload(ctx))", "errors.Join(connectionsErr, nil)")' $app -run TestAChangedMailServerIsUsedWithoutARestart
mutate "account mail goes while no mail server is in force" internal/identity/lifecycle.go \
  's.replace("\t\treturn r.Ready()", "\t\treturn r.Ready() || true")' $app -run TestAnEmptyHostTurnsMailOffOnEveryNode
mutate "test mails have no limit" internal/httpapi/handlers_mail.go \
  's.replace("if !s.mailTests.allow(", "if false && !s.mailTests.allow(")' $app -run TestTestMailsAreLimited
mutate "a failed test mail hides the answer of the server" internal/mail/server.go \
  's.replace("return fmt.Sprintf(\"%03d %s\", answer.Code, strings.ReplaceAll(answer.Msg, \"\\n\", \" \"))", "return fmt.Sprint(\"The mail could not be delivered.\")")' ./internal/mail -run TestTheSenderNamesTheStepAndTheAnswerOfTheServer
# Spec 101, wave ST1: the identity provider, the helpers, the drawing service, the metrics token
# and the name in the administration. Only a system administrator with a second factor changes
# them, the environment locks what it sets, secrets are kept sealed and out of the audit, what is
# stored reaches only allowed addresses, and every node reads it again.
mutate "an administrator changes a connection" internal/httpapi/handlers_connections.go \
  's.replace("system := Sensitive(Permission(identity.PermSystemAdministrator))", "system := Permission(identity.PermAdministrator)")' $app -run TestNobodyButASystemAdministratorChangesAConnection
mutate "a connection changes without a second factor" internal/httpapi/handlers_connections.go \
  's.replace("if !s.confirmSecondFactor(w, r, in.Code) {", "if false {")' $app -run TestAConnectionChangesOnlyWithAFreshLoginAndASecondFactor
mutate "the browser overrules the environment's connections" internal/connections/connections.go \
  's.replace("\tif lock == nil {\n\t\treturn nil\n\t}", "\tif true {\n\t\treturn nil\n\t}")' $app -run TestTheEnvironmentLocksItsConnections
mutate "the browser overrules the environment's name" internal/settings/name.go \
  's.replace("if !ok || section != SectionLook", "if true || !ok || section != SectionLook")' $app -run TestTheEnvironmentLocksTheName
mutate "keeping a secret of a connection drops it" internal/settings/secret.go \
  's.replace("case SecretKeep:\n\t\treturn stored, nil", "case SecretKeep:\n\t\treturn nil, nil")' $app -run TestSecretsAreSealedAndAuditedWithoutTheirValues
mutate "the audit keeps the secrets of the connections" internal/connections/store.go \
  's.replace("settings.SafeFields{\"issuer\",", "settings.SafeFields{\"client_secret\", \"password\", \"token\", \"issuer\",")' $app -run TestNoReadNoAuditAndNoLogOfTheConnectionsHoldsASecret
mutate "an issuer on an inside address is saved" internal/connections/check.go \
  's.replace("if s.inside(u.Hostname()) {", "if false {")' ./internal/connections -run TestAnInvalidIssuerIsRefused
mutate "an issuer on plain http is saved" internal/connections/check.go \
  's.replace("if u.Scheme != \"https\" \x26\x26 (u.Scheme != \"http\" || !s.o.Outward.AllowPrivate) {", "if u.Scheme != \"https\" \x26\x26 u.Scheme != \"http\" {")' ./internal/connections -run TestAnInvalidIssuerIsRefused
mutate "a short metrics token is saved" internal/connections/check.go \
  's.replace("len(p.Value) < minTokenLength ||", "false ||")' ./internal/connections -run TestAMetricsTokenMustBeLongAndSendable
mutate "a stored helper reaches any address" internal/app/connections.go \
  's.replace("\tif !stored {\n\t\treturn nil\n\t}", "\tif true {\n\t\treturn nil\n\t}")' $app -run 'TestAStored(Helper|Provider)ReachesOnlyAllowedAddresses'
mutate "another node never reads the connections again" internal/app/runtime.go \
  's.replace("connectionsErr := a.connections.Reload(ctx)", "connectionsErr := error(nil)")' $app -run TestChangedHelpersAndTheTokenAreUsedWithoutARestart
mutate "the policy keeps the drawing service it started with" internal/webui/webui.go \
  's.replace("contentPolicy(drawingOrigin(), publicOrigin)", "contentPolicy(\"\", publicOrigin)")' ./internal/webui -run TestThePolicyFollowsTheDrawingServiceInForce
mutate "pastes have no slots" internal/httpapi/handlers_organising.go \
  's.replace("case s.markdownBusy <- struct{}{}:\n\t\tdefer func() { <-s.markdownBusy }()\n\tdefault:\n\t\twriteError(w, http.StatusTooManyRequests, \"rate_limited\", \"Too much text is being converted right now. Try again shortly.\")\n\t\treturn\n\t}", "default:\n\t}")' ./internal/httpapi -run TestPastesWaitForAFreeSlot
mutate "an event too large stops the relay" internal/outbox/outbox.go \
  's.replace("if len(body) > MaxEventBytes {", "if false {")' ./internal/outbox -run TestAnEventTooLargeForTheQueueDoesNotStopTheOthers
# Spec 068, wave EV1: the event path in PostgreSQL. Every SQL condition of the sequencer, the
# cursors, the leases, the retries, the cleanup and the ledger check has a mutation.
ev=./internal/events/
mutate "the relay never hands over to the sequencer" internal/outbox/outbox.go \
  's.replace("if takes {", "if takes && false {")' $ev -run '^(TestASequencedEventLeavesTheOutbox|TestEveryEventReachesEveryConsumer)$'
mutate "two sequencers run at once" internal/events/sequencer.go \
  's.replace("\"SELECT pg_advisory_xact_lock($1)\", lockKey", "\"SELECT $1::bigint\", lockKey")' $ev -run '^TestOnlyOneSequencerRunsAtATime$'
mutate "the sequencer ignores the transport" internal/events/sequencer.go \
  's.replace("return t == TransportPostgres, nil", "return len(t) > 0, nil")' $ev -run '^TestUnderNATSTheRelayPublishesAndTheLogStaysEmpty$'
mutate "a published event is sequenced again" internal/events/sequencer.go \
  's.replace("SELECT id FROM outbox_events WHERE published_at IS NULL", "SELECT id FROM outbox_events WHERE true")' $ev -run '^TestAPublishedEventIsNotSequencedAgain$'
mutate "a sequenced event stays in the outbox" internal/events/sequencer.go \
  's.replace("DELETE FROM outbox_events WHERE id = ANY($1)", "DELETE FROM outbox_events WHERE false AND id = ANY($1)")' $ev -run '^TestASequencedEventLeavesTheOutbox$'
mutate "events of one page go to different lanes" internal/events/sequencer.go \
  's.replace("coalesce(o.payload->>\x27page_id\x27, ", "coalesce(")' $ev -run '^TestEventsOfOnePageKeepTheirOrder$'
mutate "the sequencer notifies nobody" internal/events/sequencer.go \
  's.replace("\"SELECT pg_notify($1, $2)\", Channel", "\"SELECT pg_notify($1 || \x27x\x27, $2)\", Channel")' $ev -run '^(TestASaveDoesNotNotify|TestANotificationWakesTheConsumers)$'
mutate "a notification wakes nothing" internal/events/listen.go \
  's.replace("return err\n\t\t}\n\t\tw.wakeAll()", "return err\n\t\t}")' $ev -run '^TestANotificationWakesTheConsumers$'
mutate "a lane reads from its start" internal/events/consumer.go \
  's.replace("WHERE lane = $1 AND pos > $2", "WHERE lane = $1 AND pos > 0 * $2")' $ev -run '^(TestEveryEventReachesEveryConsumer|TestABacklogAfterDowntimeIsDelivered)$'
mutate "a lane reads every lane" internal/events/consumer.go \
  's.replace("WHERE lane = $1 AND pos > $2", "WHERE $1 >= 0 AND pos > $2")' $ev -run '^TestEveryEventReachesEveryConsumer$'
mutate "a live lease is taken" internal/events/consumer.go \
  's.replace(" AND (lease_until IS NULL OR lease_until < now() OR lease_owner = $3)", "")' $ev -run '^(TestALiveLeaseIsNotTaken|TestAnEndedLeaseIsTakenOver)$'
mutate "an ended lease is never taken over" internal/events/consumer.go \
  's.replace("OR lease_until < now() OR", "OR lease_until < now() - interval \x271 hour\x27 OR")' $ev -run '^TestAnEndedLeaseIsTakenOver$'
mutate "the cursor moves without the lease" internal/events/consumer.go \
  's.replace("AND lane = $2 AND lease_owner = $4\"", "AND lane = $2 AND $4::uuid IS NOT NULL\"")' $ev -run '^TestALostCursorCommitRepeatsAndNeverSkips$'
mutate "a lost lease commits anyway" internal/events/consumer.go \
  's.replace("if tag.RowsAffected() == 0 {\n\t\t\treturn errLeaseLost", "if tag.RowsAffected() < 0 {\n\t\t\treturn errLeaseLost")' $ev -run '^TestALostCursorCommitRepeatsAndNeverSkips$'
mutate "a failed event is not kept for a retry" internal/events/consumer.go \
  's.replace("cause, ok := failed[e.pos]", "cause, ok := failed[-e.pos]")' $ev -run '^TestAFailedEventDoesNotHoldItsLane$'
mutate "a new consumer starts at the first event" internal/events/consumer.go \
  's.replace("SELECT $1, lane, (SELECT pos FROM event_head) FROM", "SELECT $1, lane, 0 FROM")' $ev -run '^TestCursorsStartAtTheHeadOnce$'
mutate "a second start resets the cursors" internal/events/consumer.go \
  's.replace("ON CONFLICT (consumer, lane) DO NOTHING", "ON CONFLICT (consumer, lane) DO UPDATE SET pos = EXCLUDED.pos")' $ev -run '^TestCursorsStartAtTheHeadOnce$'
mutate "a stopping worker keeps its leases" internal/events/consumer.go \
  's.replace("SET lease_owner = NULL, lease_until = NULL", "SET lease_until = NULL")' $ev -run '^TestAStoppedWorkerGivesItsLeasesBack$'
mutate "a retry runs before its time" internal/events/retries.go \
  's.replace("WHERE consumer = $1 AND next_at <= now()", "WHERE consumer = $1")' $ev -run '^TestARetryThatSucceedsIsDone$'
mutate "a consumer runs the retries of others" internal/events/retries.go \
  's.replace("WHERE consumer = $1 AND next_at <= now()", "WHERE $1 <> \x27\x27 AND next_at <= now()")' $ev -run '^TestARetryRunsOnlyForItsConsumer$'
mutate "a successful retry stays" internal/events/retries.go \
  's.replace("\"DELETE FROM event_retries WHERE consumer = $1 AND pos = $2\", c.Name, t.pos)\n\t\treturn err", "\"DELETE FROM event_retries WHERE consumer = $1 AND pos = $2 AND false\", c.Name, t.pos)\n\t\treturn err")' $ev -run '^TestARetryThatSucceedsIsDone$'
mutate "a retry never gives up" internal/events/retries.go \
  's.replace("case t.tries < len(retryWaits):", "case t.tries < 2*len(retryWaits):")' $ev -run '^TestARetryEndsInFailures$'
mutate "every retry waits the first wait" internal/events/retries.go \
  's.replace("retryWaits[t.tries].Seconds()", "retryWaits[0].Seconds()")' $ev -run '^TestARetryEndsInFailures$'
mutate "a given-up event stays in the retries" internal/events/retries.go \
  's.replace("tx.Exec(ctx, \"DELETE FROM event_retries WHERE consumer = $1 AND pos = $2\"", "tx.Exec(ctx, \"DELETE FROM event_retries WHERE consumer = $1 AND pos = $2 AND false\"")' $ev -run '^TestARetryEndsInFailures$'
mutate "a given-up event is not stored" internal/failures/failures.go \
  's.replace("_, err := tx.Exec(ctx, recordSQL, ids.New(), consumer, data, ShortError(cause))\n\treturn err", "return nil")' $ev -run '^TestARetryEndsInFailures$'
mutate "the cleanup passes a cursor" internal/events/upkeep.go \
  's.replace("(SELECT min(pos) FROM event_cursors),\n", "")' $ev -run '^TestCleanupKeepsWhatACursorHasNotPassed$'
mutate "the cleanup deletes what a retry needs" internal/events/upkeep.go \
  's.replace("(SELECT min(pos) - 1 FROM event_retries),\n", "")' $ev -run '^TestCleanupKeepsWhatARetryNames$'
mutate "the cleanup deletes events younger than seven days" internal/events/upkeep.go \
  's.replace("ORDER BY pos LIMIT 1),", "AND false ORDER BY pos LIMIT 1),")' $ev -run '^(TestCleanupKeepsTheLastSevenDays|TestCleanupKeepsEventsJustInsideTheirDays)$'
mutate "the cleanup runs without cursors" internal/events/upkeep.go \
  's.replace("\n\tWHERE EXISTS (SELECT 1 FROM event_cursors))", ")")' $ev -run '^TestCleanupWithoutCursorsDeletesNothing$'
mutate "the cleanup stops after one batch" internal/events/upkeep.go \
  's.replace("if tag.RowsAffected() < int64(batch) {", "if true {")' $ev -run '^TestCleanupDeletesInBatchesUntilDone$'
mutate "the check misses a gap" internal/events/upkeep.go \
  's.replace("case count != highest-lowest+1:", "case false:")' $ev -run '^TestTheCheckFindsAGap$'
mutate "the check misses a head behind the log" internal/events/upkeep.go \
  's.replace("case highest != head:", "case false:")' $ev -run '^TestTheCheckFindsAHeadBehindTheLog$'
mutate "the check misses a cursor past the head" internal/events/upkeep.go \
  's.replace("WHERE c.pos > h.pos ORDER BY", "WHERE c.pos > h.pos + 1000 ORDER BY")' $ev -run '^TestTheCheckFindsACursorPastTheHead$'
mutate "the check misses a retry above its cursor" internal/events/upkeep.go \
  's.replace(" OR r.pos > c.pos", "")' $ev -run '^TestTheCheckFindsARetryAboveItsCursor$'
mutate "the check misses a retry without its event" internal/events/upkeep.go \
  's.replace("WHERE c.pos IS NULL OR ", "WHERE ")' $ev -run '^TestTheCheckFindsARetryWithoutItsEvent$'
mutate "the check misses a retry of another event" internal/events/upkeep.go \
  's.replace(" OR l.id <> r.event_id", "")' $ev -run '^TestTheCheckFindsARetryOfAnotherEvent$'
mutate "the check blames a worker that just started" internal/events/upkeep.go \
  's.replace(" AND started_at < now() - make_interval(secs => $1)", "")' $ev -run '^TestTheCheckFindsAnEventWaitingTooLongWhileAWorkerRuns$'
mutate "the check counts an API node as a worker" internal/events/upkeep.go \
  's.replace("role IN (\x27all\x27, \x27worker\x27)", "role IN (\x27all\x27, \x27worker\x27, \x27api\x27)")' $ev -run '^TestAnAPINodeDoesNotCountAsAWorker$'
mutate "the check counts a gone node as a worker" internal/events/upkeep.go \
  's.replace("AND last_seen_at > now() - make_interval(secs => $1) ", "")' $ev -run '^TestAnAPINodeDoesNotCountAsAWorker$'
mutate "the lag counts an event the cursor passed" internal/events/upkeep.go \
  's.replace("l.lane = c.lane AND l.pos > c.pos", "l.lane = c.lane AND l.pos >= c.pos")' $ev -run '^TestTheLagIsTheOldestEventPastACursor$'
mutate "the worker leaves a consumer out of the log" internal/app/events.go \
  's.replace("webhookConsumer, collabConsumer}", "webhookConsumer}")' $app -run '^TestTheConsumersOfTheWorkerTakeEventsFromTheLog$'
mutate "system health misses the slowest consumer" internal/app/health.go \
  's.replace("if c.Lag > f.EventLag {", "if c.Lag < f.EventLag {")' $app -run '^TestSystemHealthReadsTheEventLag$'
mutate "the gauges of the event lag lose their consumer" internal/app/gauges.go \
  's.replace("Value: c.Lag.Seconds(), Label: metrics.Label{Name: \"consumer\", Value: c.Consumer}", "Value: c.Lag.Seconds()")' $app -run '^TestEventGaugesNameEachConsumer$'
mutate "an event waiting a minute is not news" internal/health/health.go \
  's.replace("f.Now.Sub(f.OldestEventWaiting) > EventWaitWarnAfter", "f.Now.Sub(f.OldestEventWaiting) > 2*EventWaitWarnAfter")' ./internal/health -run '^TestAnEventWaitingLongerThanAMinuteWarns$'
mutate "a consumer warns at exactly five minutes" internal/health/health.go \
  's.replace("f.EventLag > EventLagWarnAfter", "f.EventLag >= EventLagWarnAfter")' ./internal/health -run '^TestAConsumerLaggingMoreThanFiveMinutesWarns$'
mutate "every series repeats its help" internal/metrics/metrics.go \
  's.replace("if i == 0 || gauges[i-1].Name != g.Name {", "if i >= 0 {")' ./internal/metrics -run '^TestGaugesOfOneNameAreWrittenAsOneMetric$'
mutate "the listen address ignores its setting" internal/config/config.go \
  's.replace("if c.ListenDatabaseURL != \"\" {", "if false {")' ./internal/config -run '^TestTheListenAddressFallsBackToTheDatabase$'
mutate "the listen address shows its password" internal/config/report.go \
  's.replace("\"LISTEN_DATABASE_URL\": true, \"SMTP_PASSWORD\"", "\"SMTP_PASSWORD\"")' ./internal/config -run '^TestTheListenAddressIsShownWithoutItsPassword$'
# Spec 068, wave EV2: the switch, the drain of NATS, the check of the release without NATS and
# the trace column. Every condition has a mutation.
mutate "the switch takes no events lock" internal/events/switch.go \
  's.replace("\"SELECT pg_advisory_xact_lock($1)\", lockKey", "\"SELECT $1::bigint\", lockKey")' $ev -run '^TestEachEventGoesOneWayAcrossTheSwitch$'
mutate "the switch goes ahead beside an older node" internal/events/switch.go \
  's.replace("if len(behind) > 0 {", "if false {")' $ev -run '^TestTheSwitchWaitsForEveryNode$'
mutate "a node of release A, part 1, holds the switch up" internal/events/switch.go \
  's.replace("WHERE max_migration < $1 AND last_seen_at > now() - make_interval(secs => $2)\n\tORDER BY", "WHERE max_migration <= $1 AND last_seen_at > now() - make_interval(secs => $2)\n\tORDER BY")' $ev -run '^TestTheSwitchWaitsForEveryNode$'
mutate "a node gone for long holds the switch up" internal/events/switch.go \
  's.replace("WHERE max_migration < $1 AND last_seen_at > now() - make_interval(secs => $2)\n\tORDER BY", "WHERE max_migration < $1 AND $2 > 0\n\tORDER BY")' $ev -run '^TestTheSwitchWaitsForEveryNode$'
mutate "the switch leaves the cursors to the first worker" internal/events/switch.go \
  's.replace("createCursors(ctx, tx, consumers)", "createCursors(ctx, tx, nil)")' $ev -run '^TestTheCursorsStartAtTheHeadOfTheSwitch$'
mutate "a switch keeps the drain of before" internal/events/switch.go \
  's.replace("nats_drained_at = NULL FROM", "nats_drained_at = nats_drained_at FROM")' $ev -run '^(TestSwitchingAgainStartsANewDrain|TestDrainedIsSetOnlyWhenNothingWaits)$'
mutate "a switch to the transport in use counts as a change" internal/events/switch.go \
  's.replace("RETURNING o.transport <> n.transport", "RETURNING true")' $ev -run '^TestSwitchingAgainStartsANewDrain$'
mutate "an older node that comes back leaves the drain" internal/events/switch.go \
  's.replace("WHERE nats_drained_at IS NOT NULL AND `+anOlderNodeSQL", "WHERE false AND `+anOlderNodeSQL")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "NATS is asked while it carries the events or an older node runs" internal/events/switch.go \
  's.replace("case s.Transport != TransportPostgres || len(s.OlderNodes) > 0:\n\t\treturn false, nil", "case false:\n\t\treturn false, nil")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "a drain once noted is asked again" internal/events/switch.go \
  's.replace("case !s.DrainedAt.IsZero():\n\t\treturn true, nil", "case false:\n\t\treturn true, nil")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "the drain is noted while NATS holds events" internal/events/switch.go \
  's.replace("if n > 0 {", "if n > 1000 {")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "the drain is noted on an answer from before a switch" internal/events/switch.go \
  's.replace("WHERE changed_at = $3 AND NOT", "WHERE $3::timestamptz IS NOT NULL AND NOT")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "the drain is noted beside an older node that just started" internal/events/switch.go \
  's.replace("WHERE changed_at = $3 AND NOT `+anOlderNodeSQL", "WHERE changed_at = $3 AND $1 > 0 AND $2 > 0`")' $ev -run '^TestDrainedIsSetOnlyWhenNothingWaits$'
mutate "the consumers stop at once after a switch back" internal/events/switch.go \
  's.replace("WHERE l.lane = c.lane AND l.pos > c.pos", "WHERE l.lane = c.lane AND l.pos > c.pos + 1000")' $ev -run '^TestSwitchingBackToNATSLosesNothing$'
mutate "the consumers run on for ever after a switch back" internal/events/switch.go \
  's.replace("WHERE l.lane = c.lane AND l.pos > c.pos", "WHERE l.pos > c.pos")' $ev -run '^TestSwitchingBackToNATSLosesNothing$'
mutate "the consumers stop while a retry waits" internal/events/switch.go \
  's.replace("\n\t\tOR EXISTS (SELECT 1 FROM event_retries)", "")' $ev -run '^TestARetryKeepsTheConsumersRunningUnderNATS$'
mutate "the consumers wait for the first event after the switch" internal/events/switch.go \
  's.replace("(SELECT transport = \x27postgres\x27 FROM event_transport)", "false")' $ev -run '^TestSwitchingBackToNATSLosesNothing$'
mutate "the release without NATS takes a database before the switch" internal/events/switch.go \
  's.replace("if err != nil || !canSwitch {", "if err != nil || !canSwitch && false {")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "the release without NATS takes a database still on NATS" internal/events/switch.go \
  's.replace("case s.Transport != TransportPostgres:\n\t\treturn \"the events", "case false:\n\t\treturn \"the events")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "the release without NATS takes one beside an older node" internal/events/switch.go \
  's.replace("case len(s.OlderNodes) > 0:\n\t\treturn (&NodesBehindError", "case false:\n\t\treturn (&NodesBehindError")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "the release without NATS takes one not yet drained" internal/events/switch.go \
  's.replace("case s.DrainedAt.IsZero():\n\t\treturn \"NATS may", "case false:\n\t\treturn \"NATS may")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "the release without NATS misses a late publish" internal/events/switch.go \
  's.replace("WHERE published_at >= $1)", "WHERE published_at >= $1 AND false)")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "the release without NATS counts a publish before the drain as late" internal/events/switch.go \
  's.replace("WHERE published_at >= $1)", "WHERE published_at >= $1 - interval \x271 day\x27)")' $ev -run '^TestTheReleaseWithoutNATSRefusesUntilNATSIsDrained$'
mutate "a save forgets its trace" internal/outbox/outbox.go \
  's.replace("trace = &tp", "_ = tp")' $ev -run '^TestATraceGoesFromTheSaveToTheConsumer$'
mutate "the sequencer drops the trace" internal/events/sequencer.go \
  's.replace("o.created_at, o.trace", "o.created_at, NULL")' $ev -run '^TestATraceGoesFromTheSaveToTheConsumer$'
mutate "a consumer works outside the trace" internal/events/events.go \
  's.replace("tracing.ConsumeStored(ctx, e.msg.Type, c.Name, e.trace)", "tracing.ConsumeStored(ctx, e.msg.Type, c.Name, \"\")")' $ev -run '^TestATraceGoesFromTheSaveToTheConsumer$'
mutate "a retry works outside the trace" internal/events/retries.go \
  's.replace("l.created_at, coalesce(l.trace, \x27\x27),", "l.created_at, \x27\x27,")' $ev -run '^TestATraceGoesFromTheSaveToTheConsumer$'
mutate "a stored trace names no parent" internal/tracing/queue.go \
  's.replace("ctx = propagator.Extract(ctx, propagation.MapCarrier{traceparentKey: traceparent})", "")' ./internal/tracing -run '^TestAStoredEventCarriesItsTraceToItsConsumer$'
mutate "a trace is stored while tracing is off" internal/tracing/queue.go \
  's.replace("func Traceparent(ctx context.Context) string {\n\tif !On() {", "func Traceparent(ctx context.Context) string {\n\tif false {")' ./internal/tracing -run '^TestAStoredTraceIsEmptyWhenOff$'
mutate "a retry waiting in NATS does not count" internal/queue/queue.go \
  's.replace("int(info.NumPending) + info.NumAckPending", "int(info.NumPending)")' ./internal/queue -run '^TestAnEventWaitingForItsRetryCountsAsWaiting$'
mutate "only the last consumer of NATS counts" internal/queue/queue.go \
  's.replace("total += int(info.NumPending)", "total = int(info.NumPending)")' ./internal/queue -run '^TestAnEventWaitingForItsRetryCountsAsWaiting$'
mutate "a worker never starts the consumers of the log after a switch" internal/app/events.go \
  's.replace("case needed:", "case needed && false:")' $app -run '^TestARunningWorkerFollowsTheSwitchAndNotesTheDrain$'
mutate "a worker never notes the drain" internal/app/events.go \
  's.replace("return a.queue.Waiting(ctx, durables)", "return len(durables), nil")' $app -run '^TestARunningWorkerFollowsTheSwitchAndNotesTheDrain$'
# Spec 115: every optional service apart, and the two halves of the helper.
mutate "a helper shares the network of the database" compose.yaml \
  's.replace("    networks: [office]\n", "    networks: [office, default]\n")' $app -run '^TestEveryOptionalServiceHasANetworkOfItsOwn$'
mutate "a helper's network has a way out" compose.yaml \
  's.replace("  pdf:\n    internal: true\n", "  pdf:\n    internal: false\n")' $app -run '^TestEveryOptionalServiceHasANetworkOfItsOwn$'
mutate "a helper writes to its root" compose.yaml \
  's.replace("      GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_OFFICE_PASSWORD:-}\n    read_only: true\n", "      GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_OFFICE_PASSWORD:-}\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper keeps its capabilities" compose.yaml \
  's.replace("    cap_drop: [ALL]\n    mem_limit: 512m\n", "    mem_limit: 512m\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper may gain privileges" compose.yaml \
  's.replace("    tmpfs: [\"/tmp:size=64m\"]\n    security_opt: [\"no-new-privileges:true\"]\n", "    tmpfs: [\"/tmp:size=64m\"]\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper takes all the memory" compose.yaml \
  's.replace("    mem_limit: 1g\n", "")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper starts processes without end" compose.yaml \
  's.replace("    pids_limit: 512\n", "")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper takes every CPU" compose.yaml \
  's.replace("    cpus: \"1\"\n\nnetworks:\n", "\nnetworks:\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a scratch folder of a helper has no size" compose.yaml \
  's.replace("\"/tmp:size=64m\"", "\"/tmp\"")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "the office helper runs as the export half" compose.yaml \
  's.replace("      KENWERK_HELPER_ROLE: office\n", "      KENWERK_HELPER_ROLE: export\n")' $app -run '^TestTheTwoHalvesOfTheHelperRunApart$'
mutate "the office helper asks for the PDF helper's password" compose.yaml \
  's.replace("GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_OFFICE_PASSWORD:-}", "GOTENBERG_API_BASIC_AUTH_PASSWORD: ${KENWERK_PDF_PASSWORD:-}")' $app -run '^TestTheTwoHalvesOfTheHelperRunApart$'
mutate "the export half opens office files" deploy/pdf/start.sh \
  's.replace("  export) set -- --libreoffice-disable-routes \"$@\" ;;", "  export) ;;")' $app -run '^TestTheHelperImageStartsAsOneHalfOnly$'
mutate "the office half renders HTML" deploy/pdf/start.sh \
  's.replace("  office) set -- --chromium-disable-routes \"$@\" ;;", "  office) ;;")' $app -run '^TestTheHelperImageStartsAsOneHalfOnly$'
mutate "the helper starts as both halves" deploy/pdf/start.sh \
  's.replace("    exit 2\n", "")' $app -run '^TestTheHelperImageStartsAsOneHalfOnly$'
mutate "an office file goes to the PDF helper" internal/exchange/office.go \
  's.replace("\treturn officeRoute{}, false\n}", "\treturn officeRoute{strings.TrimRight(h.PDFURL, \"/\") + libreOfficeConvertPath, libreOfficeField, h.askPDF}, h.PDFURL != \"\"\n}")' $app -run '^TestAnOfficeFileNeverGoesToThePDFHelper$'
mutate "the office helper gets no password" internal/exchange/helpers.go \
  's.replace("\t\treq.SetBasicAuth(helperUser, h.OfficePassword)\n", "")' $app -run '^(TestAnOfficeFileGoesToTheOfficeHelperWithItsPassword|TestTheOfficeHelperGetsItsPasswordAndRefusesWithoutIt)$'
mutate "the office helper gets the PDF helper's password" internal/exchange/helpers.go \
  's.replace("req.SetBasicAuth(helperUser, h.OfficePassword)", "req.SetBasicAuth(helperUser, h.PDFPassword)")' $app -run '^(TestAnOfficeFileGoesToTheOfficeHelperWithItsPassword|TestTheOfficeHelperGetsItsPasswordAndRefusesWithoutIt)$'
mutate "the office helper is checked through the PDF helper" internal/exchange/health.go \
  's.replace("strings.TrimRight(h.OfficeURL, \"/\")+pdfHealthPath, h.askOfficeHelper", "strings.TrimRight(h.PDFURL, \"/\")+pdfHealthPath, h.askPDF")' $app -run '^TestTheOfficeHelperIsCheckedByItsOwnAddress$'
mutate "an installation runs two office converters" internal/config/config.go \
  's.replace("if c.CollaboraURL != \"\" && c.OfficeURL != \"\" {", "if false {")' ./internal/config/ -run '^TestOneInstallationHasOneOfficeConverter$'
mutate "the administration stores an unknown program" internal/connections/check.go \
  's.replace("\tdefault:\n\t\treturn errConverter\n", "\tdefault:\n")' $app -run '^TestAnInvalidOfficeServiceIsRefused$'
mutate "Collabora is stored with a password" internal/connections/check.go \
  's.replace("if ch.Converter == ConverterCollabora && ch.Password.Action == settings.SecretSet {", "if false {")' $app -run '^TestAnInvalidOfficeServiceIsRefused$'
mutate "choosing Collabora keeps the stored password" internal/connections/store.go \
  's.replace("r.officePassword, r.office = nil, OfficeHelper{Converter: converter, URL: address}", "r.office = OfficeHelper{Converter: converter, URL: address}")' $app -run '^TestCollaboraTakesNoPassword$'
mutate "a stored office helper is used as Collabora" internal/connections/reload.go \
  's.replace("\tcase r.office.Converter == ConverterLibreOffice:\n", "\tcase false:\n")' $app -run '^TestTheOfficeServiceNamesItsProgram$'
mutate "a stored office helper skips the guard of outgoing calls" internal/connections/reload.go \
  's.replace("v.OfficeURL, v.OfficePassword, v.OfficeStored = r.office.URL, secrets.officePassword, true", "v.OfficeURL, v.OfficePassword, v.OfficeStored = r.office.URL, secrets.officePassword, false")' $app -run '^TestAStoredOfficeHelperReachesOnlyAllowedAddresses$'
mutate "a helper publishes a port" compose.yaml \
  's.replace("    networks: [pdf]\n", "    networks: [pdf]\n    ports: [\"127.0.0.1:3000:3000\"]\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "a helper mounts a volume" compose.yaml \
  's.replace("    networks: [collab]\n", "    networks: [collab]\n    volumes: [data:/data]\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "the office helper in the environment locks nothing" internal/app/connections.go \
  's.replace("\t\toffice.setting, office.set = \"OFFICE_URL\", true\n", "")' $app -run '^TestTheOfficeHelperInTheEnvironmentLocksTheOfficeService$'
mutate "the office password is logged" internal/config/report.go \
  's.replace("\"OFFICE_PASSWORD\": true", "\"OFFICE_PASSWORD\": false")' ./internal/config/ -run '^TestTheReportNamesEverySourceAndHidesSecrets$'
mutate_web "the drawing frame loads plugins" src/components/editor/drawing.tsx \
  's.replace("    plugins: \x270\x27,\n", "")' src/components/editor/drawing.test.ts
mutate_web "a new drawing starts as a file the editor refuses" src/components/editor/drawing.tsx \
  's.replace("const EMPTY_DRAWING = \x27\x27;", "const EMPTY_DRAWING = \x27<mxfile/>\x27;")' src/components/editor/drawing.test.ts
mutate "the PDF helper fetches addresses it is given" deploy/pdf/start.sh \
  's.replace("  --api-disable-download-from \\\n", "")' $app -run TestThePDFHelperStartsLockedDown
mutate "LibreOffice in the PDF helper reaches the network" deploy/pdf/start.sh \
  's.replace("  --libreoffice-deny-private-ips \\\n", "")' $app -run TestThePDFHelperStartsLockedDown
mutate "the PDF helper offers routes Kenwerk never calls" deploy/pdf/start.sh \
  's.replace("  --pdf-disable-routes \\\n", "")' $app -run TestThePDFHelperStartsLockedDown
mutate "the PDF helper runs with every right" compose.yaml \
  's.replace("    cap_drop: [ALL]\n    mem_limit: 2g\n    pids_limit: 512\n    cpus: \"2\"\n\n  # The virus scanner (spec 111)", "    mem_limit: 2g\n    pids_limit: 512\n    cpus: \"2\"\n\n  # The virus scanner (spec 111)")' $app -run TestThePDFHelperStartsLockedDown

mutate "a private saved block reaches everyone" internal/savedblocks/savedblocks.go \
  's.replace("WHERE b.owner_id = $1\n", "WHERE b.owner_id = $1 OR true\n")' $app -run TestASavedBlockStaysPrivateUntilShared
mutate "a guest sees what members shared" internal/savedblocks/savedblocks.go \
  's.replace("u.type = '"'"'member'"'"'", "u.type IS NOT NULL")' $app -run TestAGuestDoesNotSeeSharedBlocks
mutate "anyone deletes a saved block" internal/savedblocks/savedblocks.go \
  's.replace("DELETE FROM saved_blocks WHERE id = $1 AND owner_id = $2", "DELETE FROM saved_blocks WHERE id = $1 AND $2::uuid IS NOT NULL")' $app -run TestOnlyTheOwnerChangesASavedBlock
mutate "anyone shares a saved block" internal/savedblocks/savedblocks.go \
  's.replace("UPDATE saved_blocks SET shared = $3 WHERE id = $1 AND owner_id = $2", "UPDATE saved_blocks SET shared = $3 WHERE id = $1 AND $2::uuid IS NOT NULL")' $app -run TestOnlyTheOwnerChangesASavedBlock
mutate "a saved block skips the document gate" internal/savedblocks/savedblocks.go \
  's.replace("doc, err := document.Normalize(raw)\n\tif err != nil {\n\t\treturn Block{}, err\n\t}\n\tstored, err := document.Marshal(doc)", "doc, _ := document.Normalize(raw)\n\tstored, err := document.Marshal(doc)\n\tstored = raw")' $app -run TestASavedBlockPassesTheDocumentGate
mutate "a spotlight button takes any address" internal/document/attrs.go \
  's.replace("safe, err := SafeHref(href)\n\tif err != nil {\n\t\treturn err\n\t}\n\tkeepText(in, out, \"button_text\", maxButtonBytes)", "safe := href\n\tkeepText(in, out, \"button_text\", maxButtonBytes)")' ./internal/document/
mutate "an image link takes any address" internal/document/attrs.go \
  's.replace("safe, err := SafeHref(href)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tout[\"href\"] = address.KeyFree(safe)", "out[\"href\"] = href")' ./internal/document/
mutate "an inline image points anywhere" internal/document/attrs.go \
  's.replace("func cleanInlineImage(in, out map[string]any) error {\n\tid, ok := attachmentID(in)\n\tif !ok {\n\t\treturn errors.New(\"images must point to an attachment; external images are not allowed\")\n\t}", "func cleanInlineImage(in, out map[string]any) error {\n\tid, _ := attachmentID(in)")' ./internal/document/
mutate "a panel emoji takes markup" internal/document/attrs.go \
  's.replace("if !isEmoji(emoji) {\n\t\treturn errors.New(\"a panel takes one emoji\")\n\t}\n", "")' ./internal/document/
mutate "an unknown block reaches an export" internal/document/html.go \
  's.replace("w.b.WriteString(`<p class=\"unknown-block\">Block not shown: ` + esc(name) + `</p>`)", "orig, _ := n.Attrs[\"original\"].(string)\n\t\tw.b.WriteString(name + orig)")' ./internal/document/
# Wave SV1: addresses of image links and spotlight buttons, on every save and when rendered.
mutate "an API writer takes an image link that runs code" internal/document/attrs.go \
  's.replace("safe, err := SafeHref(href)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tout[\"href\"] = address.KeyFree(safe)", "out[\"href\"] = href")' $app -run '^TestEveryWriterRefusesAnImageLinkOrButtonThatRunsCode$'
mutate "an API writer takes a button that runs code" internal/document/attrs.go \
  's.replace("safe, err := SafeHref(href)\n\tif err != nil {\n\t\treturn err\n\t}\n\tkeepText(in, out, \"button_text\", maxButtonBytes)", "safe := href\n\tkeepText(in, out, \"button_text\", maxButtonBytes)")' $app -run '^TestEveryWriterRefusesAnImageLinkOrButtonThatRunsCode$'
mutate "a bundle stores an address that runs code" internal/pages/imported.go \
  's.replace("doc, err := document.Normalize(v.Document)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}", "doc, err := document.Parse(v.Document)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}")' $app -run '^TestABundleWithAStoredImageLinkOrButtonThatRunsCodeIsRefused$'
mutate "a stored image link that runs code reaches an export" internal/document/html.go \
  's.replace("href, err := SafeHref(stored)\n\thasLink := err == nil", "href := stored\n\thasLink := href != \"\"")' ./internal/document/ -run '^TestAStoredImageLinkOrButtonThatRunsCodeIsNoLinkInAnExport$'
mutate "a stored button that runs code reaches an export" internal/document/html.go \
  's.replace("href, err := SafeHref(stored)\n\tif text != \"\" && (err != nil || strings.HasPrefix(href, \"/\")) {", "href := stored\n\tif text != \"\" && strings.HasPrefix(href, \"/\") {")' ./internal/document/ -run '^TestAStoredImageLinkOrButtonThatRunsCodeIsNoLinkInAnExport$'
mutate "a stored button that runs code reaches Markdown" internal/document/markdown.go \
  's.replace("if href, err := SafeHref(stored); err == nil {", "if href := stored; href != \"\" {")' ./internal/document/ -run '^TestAStoredButtonThatRunsCodeIsNoLinkInMarkdown$'
mutate "a button address ends its link in Markdown" internal/document/markdown.go \
  's.replace("\"](\"+markdownAddress(href)+\")\")", "\"](\"+href+\")\")")' ./internal/document/ -run '^TestAButtonAddressCannotEndItsLinkInMarkdown$'
# Wave U (spec 030).
mutate "the user list names spaces a guest cannot open" internal/identity/users.go \
  's.replace("FROM perm_spaces(u.id, '"'"'space.view'"'"', NULL) ps JOIN spaces s ON s.id = ps.space_id", "FROM spaces s")' $app -run TestTheUserListNamesTheSpacesOfAGuestOnly
mutate "the content screen ignores the last day of a change" internal/pages/content.go \
  's.replace("p.updated_at < $20::timestamptz + interval '"'"'1 day'"'"'", "p.updated_at < $20::timestamptz")' $app -run TestContentFiltersByTheDayOfChangeAndOfCreation
mutate "the reach of a person counts pages of others" internal/identity/lifecycle.go \
  's.replace("FROM pages p WHERE COALESCE(p.owner_id, p.created_by) = $1 AND p.status", "FROM pages p WHERE p.status")' $app -run TestAnAdministratorSeesTheReachOfAPersonButNoTitles
mutate "a good login ends the count of its whole address" internal/httpapi/login_limits.go \
  's.replace("\tif failures[keys.accountAtAddress] == 0 {\n\t\treturn nil\n\t}\n\treturn s.deps.Identity.ForgetLoginFailures(ctx, keys.accountAtAddress)", "\treturn s.deps.Identity.ForgetLoginFailures(ctx, keys.address)")' $app -run '^TestOwnGoodLoginsDoNotBuyGuessesOnAnyNode$'
mutate "a word asks for no other forms" internal/search/forms.go \
  's.replace("\tall := forms(strings.ToLower(word))", "\tall := []string{strings.ToLower(word)}")' $app -run TestSearchFindsWordFormsAndKeepsTheExactTitleFirst
mutate "quotes ask for other forms too" internal/search/language.go \
  's.replace("parts = append(parts, p.exactTerm(word))", "parts = append(parts, p.term(word))")' $app -run TestSearchFindsWordFormsAndKeepsTheExactTitleFirst
mutate "the Files screen ignores the name" internal/attachments/versions.go \
  's.replace("`+fileNameWords+`", "true")' $app -run TestTheFilesScreenFiltersAndOffersOnlyWhatMayBeSeen

# Spec 031: the order of work, readiness, hashing and reuse of permission facts.
mutate "a save waits behind reading" internal/httpapi/admission.go \
  's.replace("\tif !isRead(r) {\n\t\tfor _, prefix := range signInPaths {", "\tif r.Method == \"\" {\n\t\tfor _, prefix := range signInPaths {")' ./internal/httpapi/ -run TestEachRequestHasTheRightClass
mutate "reading takes the reserve of saving" internal/httpapi/admission.go \
  's.replace("read := max(poolSize-quarter, 1)", "read := max(poolSize, 1)")' ./internal/httpapi/ -run TestReadingLeavesAQuarterOfThePoolForSaving
mutate "search does not count against reading" internal/httpapi/admission.go \
  's.replace("\t\ttaken = append(taken, a.gates[classRead])\n", "")' ./internal/httpapi/ -run TestSearchNeverTakesTheReserveOfSaving
mutate "the queue has no end" internal/httpapi/admission.go \
  's.replace("if g.waiting.Add(1) > g.maxWaiting {", "if g.waiting.Add(1) < 0 {")' ./internal/httpapi/ -run TestPastTheWaitingLimitTheAnswerComesAtOnce
mutate "probes wait in line" internal/httpapi/admission.go \
  's.replace("\t\t\tif r.URL.Path == path {\n\t\t\t\tnext.ServeHTTP(w, r)\n\t\t\t\treturn\n\t\t\t}", "\t\t\t_ = path")' ./internal/httpapi/ -run TestProbesAndMetricsNeverWait
mutate "a long queue is not reported" internal/httpapi/admission.go \
  's.replace("if g.waiting.Load() > g.maxWaiting/2 {", "if g.waiting.Load() < 0 {")' ./internal/httpapi/ -run TestReadinessSaysBusyWhenAQueueIsLong
mutate "a write reuses old permission facts" internal/httpapi/admission.go \
  's.replace("\t\tif isRead(r) {\n\t\t\tr = r.WithContext(permissions.WithMemo", "\t\tif true {\n\t\t\tr = r.WithContext(permissions.WithMemo")' ./internal/httpapi/ -run TestOnlyAReadReusesPermissionFacts
mutate "a full pool is not called busy" internal/httpapi/server.go \
  's.replace("return stat.AcquiredConns() >= stat.MaxConns()", "return stat.AcquiredConns() > stat.MaxConns()")' $app -run TestReadyzSaysBusyAsANoteWhileItAnswersReady
mutate "hashes run without a limit" internal/identity/password.go \
  's.replace("\tselect {\n\tcase hashSlots <- struct{}{}:", "\tselect {\n\tdefault:\n\tcase hashSlots <- struct{}{}:")' ./internal/identity/ -run TestNoMoreHashesRunAtOnceThanTheLimit
mutate "a memo mixes up people" internal/permissions/memo.go \
  's.replace("\tu, ok := m.users[id]\n\treturn u, ok", "\tfor _, u := range m.users {\n\t\treturn u, true\n\t}\n\treturn UserFacts{}, false")' ./internal/permissions/ -run TestTheMemoKeepsEachPersonsOwnFactsAndLivesOneContext
# Files at rest (SEC-725, spec 032).
mutate "a file is stored plain" internal/storage/encrypted.go \
  's.replace("if _, err := e.inner.Put(ctx, key, enc, MaxCiphertext(maxBytes)); err != nil {", "if _, err := e.inner.Put(ctx, key, io.MultiReader(bytes.NewReader(magic), r), MaxCiphertext(maxBytes)); err != nil {\n\t\t_ = enc")' $app -run TestAFileIsStoredEncryptedAndComesBackWhole
mutate "a plain file is served after the job" internal/storage/encrypted.go \
  's.replace("\tif done {\n\t\t_ = f.Close()\n\t\treturn nil, ErrNotEncrypted", "\tif false && done {\n\t\t_ = f.Close()\n\t\treturn nil, ErrNotEncrypted")' ./internal/storage/ -run TestPlainFilesAreReadUntilEveryFileIsEncrypted
mutate "a file cut at a chunk border opens" internal/storage/encrypted.go \
  's.replace("\tif last {\n\t\taad[8] = 1\n\t}", "")' ./internal/storage/ -run TestAFileCutShortOrChangedNeverOpensOrReads
mutate "a file key is not bound to its name" internal/storage/encrypted.go \
  's.replace("func keyContext(key string) string { return \"storage-file:\" + key }", "func keyContext(key string) string { return \"storage-file\" }")' ./internal/storage/ -run TestAFileMovedUnderAnotherNameDoesNotOpen
mutate "the job never refuses plain files" internal/app/encryption.go \
  's.replace("\ta.encrypted.MarkEveryFileEncrypted()\n", "").replace("UPDATE storage_state SET encrypted_all_at = now()", "UPDATE storage_state SET encrypted_all_at = NULL")' $app -run TestOldPlainFilesAreEncryptedThenPlainIsRefused
mutate "a preview is converted on every request" internal/exchange/previews.go \
  's.replace("if kept, err := s.store.Open(ctx, key); err == nil {", "if kept, err := s.store.Open(ctx, key+\"-never\"); err == nil {")' $app -run TestAnOfficePreviewIsMadeOncePerVersionAndDroppedWhenUnused
mutate "the purge drops previews in use" internal/exchange/previews.go \
  's.replace("\t\tdelete(kept, hex.EncodeToString(raw))\n", "\t\t_ = raw\n")' $app -run TestAnOfficePreviewIsMadeOncePerVersionAndDroppedWhenUnused
mutate "the notification cursor skips what shares a time" internal/notify/list.go \
  's.replace(" OR (n.created_at = $5 AND $7::uuid IS NOT NULL AND n.id > $7)", "")' $app -run TestPagingNotificationsWithACursorSkipsNothingThatSharesATime
mutate "the panel shows a thread kept for editors to a reader" internal/notify/excerpts.go \
  's.replace("AND (NOT c.editors_only OR c.page_id IN", "AND (c.editors_only OR NOT c.editors_only OR c.page_id IN")' $app -run TestThePanelShowsTheStartOfACommentOnlyToWhoMayReadIt
mutate "the panel shows a removed comment" internal/notify/excerpts.go \
  's.replace(" AND c.trash_item_id IS NULL", "")' $app -run TestThePanelShowsTheStartOfACommentOnlyToWhoMayReadIt
mutate "the tabs of the panel do not split" internal/notify/list.go \
  's.replace("return \"(n.reason = \" + reason + \" AND NOT", "return \"(\" + reason + \" <> \u0027\u0027 AND NOT")' $app -run TestTheTabsSplitWhatIsAimedAtYouFromWhatYouWatch
mutate "a comment on your own page counts as only watched" internal/notify/list.go \
  's.replace("var aimedAtOwner = []string{TypeComment, TypeReaction}", "var aimedAtOwner = []string{}")' $app -run TestTheTabsSplitWhatIsAimedAtYouFromWhatYouWatch
mutate "mark all as read ignores the tab" internal/notify/list.go \
  's.replace("AND ($2::boolean IS NULL OR `+watchedRow(\"$1\", \"$3\", \"$4\")+` = $2)", "AND ($2::boolean IS NULL OR $3 <> \u0027\u0027 OR $4::text[] IS NULL)")' $app -run TestTheTabsSplitWhatIsAimedAtYouFromWhatYouWatch
mutate "the old master key is retired while it is still needed" internal/app/keyrotation.go \
  's.replace("\tif !rep.AllCurrent() {\n\t\treturn rep, ErrOldKeyStillNeeded", "\tif false {\n\t\treturn rep, ErrOldKeyStillNeeded")' $app -run TestTheOldKeyCannotBeRetiredBeforeEverythingIsSealedAgain
mutate "a check counts an older key as current" internal/app/keyrotation.go \
  's.replaceAll("if id != r.CurrentKey {", "if false && id != r.CurrentKey {")' $app -run TestTheOldKeyCannotBeRetiredBeforeEverythingIsSealedAgain
mutate "resealing overwrites a value changed meanwhile" internal/app/keyrotation.go \
  's.replace("AND secret_sealed = $3`", "AND $3::bytea IS NOT NULL`").replace("AND secret = $3`", "AND $3::bytea IS NOT NULL`").replace("AND old_secret = $3`", "AND $3::bytea IS NOT NULL`").replace("AND sealed = $3`", "AND $3::bytea IS NOT NULL`")' $app -run TestAValueChangedWhileItIsSealedAgainKeepsTheNewValue
mutate "a check passes a value that does not open" internal/app/keyrotation.go \
  's.replace("if _, err := k.Open(sealed, purpose); err != nil {", "if _, err := k.Open(sealed, purpose); err != nil && false {")' $app -run TestAWrongKeyIsNamedForEveryValueAndFileWithoutShowingThem
mutate "a deep check reads only the end of a file" internal/app/keyrotation.go \
  's.replace("\tif !deep {\n\t\treturn nil\n\t}", "\tif true {\n\t\treturn nil\n\t}")' $app -run TestADeepCheckFindsDamageInsideAFile
mutate "the encryption job starts at the first file every run" internal/app/encryption.go \
  's.replace("\t\tif name <= cursor {\n\t\t\tcontinue\n\t\t}", "\t\tif false && name <= cursor {\n\t\t\tcontinue\n\t\t}")' $app -run TestTheEncryptionJobGoesOnWhereTheLastRunStopped
mutate "a value of an unknown key is tried with the current one" internal/keys/keys.go \
  's.replace("\t\te, ok := k.byID(sealed[1 : 1+idSize])\n\t\tif !ok {\n\t\t\treturn nil, ErrNoKey\n\t\t}", "\t\te := k.current")' ./internal/keys/ -run TestAValueNamingAKeyThatIsNotLoadedFailsClearly
mutate "promote drops the old key" internal/keys/rotate.go \
  's.replace("\t\t\tif err := writeFile(path+PreviousSuffix, kek); err != nil {\n\t\t\t\treturn \"\", err\n\t\t\t}", "\t\t\t_ = kek")' ./internal/keys/ -run TestTheKeyCanBeReplacedWhileEveryValueStaysReadable
mutate "a second key change starts while the first is unfinished" internal/keys/rotate.go \
  's.replace("\tif _, err := os.Stat(path + PreviousSuffix); err == nil {\n\t\treturn \"\", ErrPreviousPresent\n\t}", "")' ./internal/keys/ -run TestANewChangeWaitsUntilTheLastOneIsFinished
# Spec 035: blueprints 05 and 06.
mutate "the PDF helper gets no password" internal/exchange/helpers.go \
  's.replace("\t\treq.SetBasicAuth(helperUser, h.PDFPassword)\n", "")' $app -run TestThePDFHelperGetsItsPasswordAndRefusesWithoutIt
mutate "a password is hashed as typed, not as NFC" internal/identity/password.go \
  's.replace("func HashPassword(ctx context.Context, pw string, p Params) (string, error) {\n\tpw = norm.NFC.String(pw)\n", "func HashPassword(ctx context.Context, pw string, p Params) (string, error) {\n")' ./internal/identity/ -run TestAPasswordIsTheSameComposedOrDecomposed
mutate "a password may hold the product name" internal/identity/lifecycle.go \
  's.replace(", local, productWord)", ", local)")' ./internal/identity/ -run TestANewPasswordCannotHoldTheNameOfTheProduct
mutate "a title keeps the marks that reverse reading" internal/pages/pages.go \
  's.replace("strings.TrimSpace(plaintext.WithoutDirectionMarks(title))", "strings.TrimSpace(plaintext.WithoutDirectionMarks(\"\") + title)")' $app -run TestNamesLoseTheMarksThatReverseReading
mutate "a parent can be deleted alone and its children fall open" internal/db/migrations/0035_no_fall_open.sql \
  's.replace("ON DELETE NO ACTION", "ON DELETE SET NULL")' $app -run TestDeletingAParentAloneIsRefusedSoNothingFallsOpen
mutate "ending one person's sessions ends everyone's" internal/identity/factors.go \
  's.replace("query, args = \"DELETE FROM sessions WHERE user_id = $1\", []any{id}", "query, args = \"DELETE FROM sessions\", []any{}")' $app -run TestAnOperatorEndsTheSessionsOfOnePersonOrOfEveryone
mutate "a step-up through the provider takes an old login" internal/sso/sso.go \
  's.replace("if f.FreshAfter != 0 && c.AuthTime < f.FreshAfter {", "if false && c.AuthTime < f.FreshAfter {")' $app -run TestAStepUpThroughTheProviderNeedsALoginAfterItStarted
# Spec 033: a rule of the instance acts only in its chosen spaces, the user list filters, and guests show.
mutate "a chosen space does not narrow a rule" internal/automation/definition.go \
  's.replace("return len(d.Spaces) == 0 || space == nil || slices.Contains(d.Spaces, *space)", "return true")' $app -run TestAnInstanceRuleActsOnlyInTheSpacesItWasGiven
mutate "a rule of a space chooses spaces" internal/automation/service.go \
  's.replace("\tif spaceID != nil {\n\t\treturn apperr.Invalid(\"Only a rule of the whole instance chooses spaces.\")", "\tif spaceID != nil && false {\n\t\treturn apperr.Invalid(\"Only a rule of the whole instance chooses spaces.\")")' $app -run TestOnlyAnInstanceRuleChoosesSpacesAndOnlyRealOnes
mutate "a lookup looks outside the chosen spaces" internal/automation/run.go \
  's.replace("AND (cardinality($7::uuid[]) = 0 OR p.space_id = ANY($7))", "AND (cardinality($7::uuid[]) >= 0)")' $app -run TestAFindStepOfAnInstanceRuleLooksOnlyInItsSpaces
mutate "the user list ignores the space" internal/identity/users.go \
  's.replace("AND ($11::uuid IS NULL OR $11 IN (SELECT ps.space_id FROM perm_spaces(u.id, '"'"'space.view'"'"', NULL) ps))", "AND ($11::uuid IS NULL OR true)")' $app -run TestTheUserListFiltersByRoleAndBySpace
mutate "a guest is not marked" internal/permissions/access.go \
  's.replace("holders[i].Guest = holders[i].Subject.Type == SubjectUser && slices.Contains(guests, holders[i].Subject.ID)", "holders[i].Guest = len(guests) < 0")' $app -run TestWhoHasAccessShowsHowAndExportsSafely
mutate "anyone makes a role" internal/permissions/roles.go \
  's.replace("if !u.Active || !slices.Contains(u.Global, identity.PermAdministrator) {", "if false && !u.Active {")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a built-in role changes its meaning" internal/permissions/roles.go \
  's.replace("if r.BuiltIn != \"\" {\n\t\t\treturn apperr.Conflict(\"built_in\", \"A built-in role keeps", "if false {\n\t\t\treturn apperr.Conflict(\"built_in\", \"A built-in role keeps")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a built-in role can be deleted" internal/permissions/roles.go \
  's.replace("if r.BuiltIn != \"\" {\n\t\t\treturn apperr.Conflict(\"built_in\", \"A built-in role cannot be deleted.\")", "if false {\n\t\t\treturn apperr.Conflict(\"built_in\", \"A built-in role cannot be deleted.\")")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a role in use is deleted from under the people who hold it" internal/permissions/roles.go \
  's.replace("if r.InUse > 0 {\n\t\t\treturn apperr.Conflict(\"role_in_use\"", "if false {\n\t\t\treturn apperr.Conflict(\"role_in_use\"")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a role in use gains space administration" internal/permissions/roles.go \
  's.replace("slices.Contains(difference(in.Permissions, r.Permissions), SpaceAdminister)", "false")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a role in use changes without a confirmation" internal/permissions/roles.go \
  's.replace("if !confirm {", "if false {")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "a role with system administration needs no system administrator" internal/permissions/roles.go \
  's.replace("if !ok {\n\t\treturn apperr.Conflict(\"needs_system_administrator\"", "if false && !ok {\n\t\treturn apperr.Conflict(\"needs_system_administrator\"")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "giving roles skips the limits of managing access" internal/permissions/roles.go \
  's.replace("if err := s.mayChangeSubject(ctx, tx, c, spaceID, sub, before, after); err != nil {", "if err := error(nil); err != nil {")' $perms -run TestAssigningRolesKeepsTheLimitsOfManagingAccess
mutate "instance roles can remove the last administrator" internal/permissions/roles.go \
  's.replace("if err := s.keepsAnAdministrator(ctx, tx, c); err != nil {\n\t\t\treturn err\n\t\t}\n\t\treturn recordChange", "if err := error(nil); err != nil {\n\t\t\treturn err\n\t\t}\n\t\treturn recordChange")' $perms -run TestAssigningRolesKeepsTheLimitsOfManagingAccess
mutate "anyone previews the roles of a space" internal/permissions/roles.go \
  's.replace("learns nothing from the answer.\n\t\tif err := s.RequireSpace(ctx, tx, c.UserID, spaceID, SpaceManageAccess); err != nil {", "learns nothing from the answer.\n\t\tif err := error(nil); err != nil {")' $perms -run TestPreviewingRolesSaysWhatChangesAndChangesNothing
mutate "a role preview ignores the roles chosen" internal/permissions/roles.go \
  's.replace("out, err = previewAgainst(ctx, tx, sub, before, after)", "out, err = previewAgainst(ctx, tx, sub, before, nil)")' $perms -run TestPreviewingRolesSaysWhatChangesAndChangesNothing
mutate "a role preview promises what the change refuses" internal/permissions/roles.go \
  's.replace("cannot happen.\n\t\tif err := s.mayChangeSubject(ctx, tx, c, spaceID, sub, before, after); err != nil {", "cannot happen.\n\t\tif err := error(nil); err != nil {")' $perms -run TestPreviewingRolesSaysWhatChangesAndChangesNothing
mutate "a preview hides that someone loses the space" internal/permissions/access.go \
  's.replace("out.LosesView = slices.Contains(out.Loses, SpaceView)", "out.LosesView = false")' $perms -run TestPreviewingRolesSaysWhatChangesAndChangesNothing
mutate "adopting grants as roles drops a permission" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("PERFORM rbac_set_exact(g.space_id, g.subject_type, g.subject_id, g.perms);", "PERFORM rbac_set_exact(g.space_id, g.subject_type, g.subject_id, g.perms[2:]);")' $perms -run TestAdoptingGrantsChangesNoDecision
mutate "a changed role does not reach the people who hold it" internal/db/migrations/0036_roles.sql \
  's.replace("FOR EACH ROW EXECUTE FUNCTION rbac_role_changed();", "FOR EACH ROW WHEN (false) EXECUTE FUNCTION rbac_role_changed();")' $perms -run TestRolesRefuseWhatWouldChangeAccessQuietly
mutate "taking a role away leaves its grants behind" internal/db/migrations/0036_roles.sql \
  's.replace("DELETE FROM space_grants g WHERE g.space_id = sp", "DELETE FROM space_grants g WHERE false AND g.space_id = sp")' $perms -run TestAssigningRolesKeepsTheLimitsOfManagingAccess
mutate "the application role writes grants itself" internal/db/db.go \
  's.replace("\"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON space_grants FROM \" + ident,", "")' ./internal/db/ -run TestApplicationRoleGrantsOnlyThroughRoles
mutate "publishing a site needs space administration again" internal/sites/sites.go \
  's.replace("RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SitePublish); err != nil {\n\t\treturn Site{}, err", "RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceAdminister); err != nil {\n\t\treturn Site{}, err")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "a public link needs space administration again" internal/sites/links.go \
  's.replace("permissions.SitePublish)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "automation rules need space administration again" internal/automation/service.go \
  's.replace("permissions.SpaceAutomation)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "webhooks need space administration again" internal/webhooks/webhooks.go \
  's.replace("permissions.SpaceAutomation)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "space templates need space administration again" internal/templates/templates.go \
  's.replace("permissions.SpaceTemplates)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "the audit of a space needs space administration again" internal/pages/lists.go \
  's.replace("permissions.SpaceAudit)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "a space template is made by anyone who sees the space" internal/templates/templates.go \
  's.replace("permissions.SpaceTemplates)", "permissions.SpaceView)")' $app -run TestAdministeringASpaceNoLongerHoldsWhatWasSplitOff
mutate "administering a space still holds what was split off it" internal/permissions/evaluate.go \
  's.replace("return in.Action, holds(in, in.Action)", "return in.Action, holds(in, in.Action) || holds(in, SpaceAdminister)")' $perms -run TestMatrixEvaluate
mutate "what was split off administering stops on an archived page" internal/permissions/evaluate.go \
  's.replace("\treturn splitOffAdminister(action)\n}\n\n// worksWhenArchived", "\treturn false\n}\n\n// worksWhenArchived")' $perms -run TestMatrixEvaluate
mutate "adoption leaves out what was split off" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("AS f(p)\n        WHERE NOT EXISTS", "AS f(p)\n        WHERE false AND NOT EXISTS")' $perms -run TestAdoptingGrantsChangesNoDecision
mutate "a permission set with administering becomes a role without what was split off" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("rbac_with_split_off(s.permissions));", "s.permissions);")' $perms -run TestAdoptingGrantsChangesNoDecision
mutate "an old bundle loses what the broader permission gave" internal/exchange/bundlein.go \
  's.replace("version < heldSince[finer]", "version < 0")' ./internal/exchange/ -run TestABundleFromBeforeTheSplitKeepsWhatTheBroaderPermissionGave
# Spec 040: eight more permissions split off broader ones, and facts kept between requests.
mutate "a version 2 bundle gains what it already held" internal/exchange/bundlein.go \
  's.replace("version < heldSince[finer]", "version <= heldSince[finer]")' ./internal/exchange/ -run TestABundleOfVersionTwoGainsOnlyTheLaterSplit
mutate "labels need space administration again" internal/pages/labels.go \
  's.replaceAll("permissions.SpaceLabels)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "statuses need space administration again" internal/pages/ownership.go \
  's.replace("permissions.SpaceStatuses)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "the review period needs space administration again" internal/pages/ownership.go \
  's.replace(/permissions.SpaceStatuses\)([\s\S]*)permissions.SpaceStatuses\)/, "permissions.SpaceStatuses)$1permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "the approval rule needs space administration again" internal/pages/approvals.go \
  's.replaceAll("permissions.SpaceApprovals)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "the look of a space needs space administration again" internal/spaces/settings.go \
  's.replace("return s.requirePermission(ctx, tx, c, id, permissions.SpaceLook)", "return s.requirePermission(ctx, tx, c, id, permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "shortcuts need space administration again" internal/spaces/shortcuts.go \
  's.replace("permissions.SpaceLook)", "permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "watchers need space administration again" internal/watches/watches.go \
  's.replaceAll("permissions.PageWatchers,", "permissions.SpaceAdminister,")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "a bundle needs space administration again" internal/exchange/bundle.go \
  's.replace("spaceID, permissions.SpaceBundle)", "spaceID, permissions.SpaceAdminister)")' $app -run TestEachSplitPermissionWorksWithoutAdministering
mutate "a bundle no longer needs export" internal/exchange/bundle.go \
  's.replace("if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceExport); err != nil {\n\t\treturn ExportRun{}, err\n\t}\n\tallowed, err := s.mayUseFormat(ctx, c.UserID, FormatBundle)", "allowed, err := s.mayUseFormat(ctx, c.UserID, FormatBundle)")' $app -run TestABundleStillNeedsExport
mutate "asking for guests needs only manage access again" internal/sharing/invitations.go \
  's.replace("spaceID, permissions.SpaceInviteGuests); err != nil {", "spaceID, permissions.SpaceManageAccess); err != nil {")' $app -run TestAskingForGuestsIsItsOwnPermission
mutate "administering no longer asks for guests" internal/permissions/evaluate.go \
  's.replace("holds(in, SpaceInviteGuests) || holds(in, SpaceAdminister)", "holds(in, SpaceInviteGuests)")' $perms -run TestMatrixEvaluate
mutate "moving out needs only edit again" internal/pages/move.go \
  's.replace("[]string{permissions.PageMoveOut, permissions.CreatePermission(p.Kind)}", "[]string{permissions.PageEdit, permissions.CreatePermission(p.Kind)}")' $app -run TestMovingAPageToAnotherSpaceIsItsOwnPermission
mutate "the impact of a move out needs only edit" internal/pages/move.go \
  's.replace("action = permissions.PageMoveOut", "action = permissions.PageEdit")' $app -run TestMovingAPageToAnotherSpaceIsItsOwnPermission
mutate "an edit restriction does not stop a move out" internal/permissions/evaluate.go \
  's.replace("AttachmentAdd, ActionAttachmentDelete, PageMoveOut, DatabaseEdit:", "AttachmentAdd, ActionAttachmentDelete, DatabaseEdit:")' $perms -run TestMatrixEvaluate
mutate "asking for guests stops in an archived space" internal/permissions/evaluate.go \
  's.replace("AnalyticsView,\n\t\tSpaceInviteGuests:", "AnalyticsView:")' $perms -run TestMatrixEvaluate
# Migration 0051 holds the latest rbac_split_off, so the mutations of the split aim there.
# rbac_split_off is defined last in migration 0061 since spec 073.
mutate "the migration gives editors no move out" internal/db/migrations/0070_template_rights.sql \
  's.replace("WHEN '"'"'page.edit'"'"' THEN ARRAY['"'"'page.move_out'"'"', '"'"'database.edit'"'"'", "WHEN '"'"'page.edit'"'"' THEN ARRAY['"'"'database.edit'"'"'")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "the migration leaves existing roles as they were" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("WHERE scope = '"'"'space'"'"' AND permissions IS DISTINCT FROM rbac_with_split_off(permissions);", "WHERE scope = '"'"'space'"'"' AND permissions IS DISTINCT FROM rbac_with_split_off(permissions) AND false;")' $perms -run TestBuiltInRolesMatchTheTemplates
mutate "kept facts ignore the permission generation" internal/permissions/factcache.go \
  's.replace("\treturn gen == c.gen\n", "\treturn true\n").replace("\tif gen > c.gen {", "\tif false {")' $perms -run TestAChangeEndsKeptFactsAtOnce
# Since migration 0057 the counting triggers are those of 0057, counted at commit (spec 071).
mutate "a revoked space grant does not count" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("ON space_grants\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE", "ON space_grants\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (false) EXECUTE")' $perms -run TestAChangeEndsKeptFactsAtOnce
mutate "leaving a group does not count" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("ON group_members\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE", "ON group_members\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (false) EXECUTE")' $perms -run TestAChangeEndsKeptFactsAtOnce
# The trigger on spaces is made again in migration 0061, which also counts the side of a pair.
mutate "archiving a space does not count" internal/db/migrations/0061_publishing.sql \
  's.replace("ON spaces\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE", "ON spaces\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (false) EXECUTE")' $perms -run TestAChangeEndsKeptFactsAtOnce
mutate "disabling an account does not count" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("ON users\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE", "ON users\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (false) EXECUTE")' $perms -run TestAChangeEndsKeptFactsAtOnce
mutate "losing the product does not count" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("ON global_grants\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE", "ON global_grants\n    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (false) EXECUTE")' $perms -run TestAChangeEndsKeptFactsAtOnce
mutate "an account past its end stays active while kept" internal/permissions/factcache.go \
  's.replace("\tu.Active = activeAt(e.status, e.expires, c.now())\n", "")' $perms -run TestAKeptAccountEndsAtItsEndDate
mutate "kept facts never grow old" internal/permissions/factcache.go \
  's.replace("return c.now().Sub(at) < FactMaxAge", "return true")' $perms -run TestKeptFactsEndWithTheirGenerationAndTheirAge
mutate "a request from before a change uses kept facts" internal/permissions/factcache.go \
  's.replace("\treturn gen == c.gen\n", "\treturn gen <= c.gen\n")' $perms -run TestKeptFactsEndWithTheirGenerationAndTheirAge
mutate "a purged page leaves its reactions" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("CREATE TRIGGER pages_take_reactions AFTER DELETE ON pages\n    FOR EACH ROW", "CREATE TRIGGER pages_take_reactions AFTER DELETE ON pages\n    FOR EACH ROW WHEN (false)")' $app -run TestAPurgedPageLeavesNothingBehind
mutate "a list shows a hidden page" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND p.archived_at IS NULL\n      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)", "      AND p.archived_at IS NULL")' $app -run TestNoListShowsAHiddenPageOrWhatHangsOnIt
mutate "a move out of a restricted branch needs no right to restrict" internal/pages/move.go \
  's.replace("\tif len(lost) \x3e 0 {\n\t\tif err := s.perms.RequirePage(ctx, tx, c.UserID, p.ID, permissions.RestrictionManage, uuid.Nil); err != nil {", "\tif len(lost) \x3c 0 {\n\t\tif err := s.perms.RequirePage(ctx, tx, c.UserID, p.ID, permissions.RestrictionManage, uuid.Nil); err != nil {")' $app -run TestNoPlaceChangeOpensAPage
mutate "the faster list forgets the archive" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND p.archived_at IS NULL\n", "")' $perms -run TestMatrixSQLAgreesWithEvaluate
mutate "the faster hidden pages miss a group" internal/db/migrations/0040_finer_permissions.sql \
  's.replace("OR (r.subject_type = '"'"'group'"'"' AND r.subject_id IN\n                   (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = u)))))", "OR false)))")' $perms -run TestMatrixSQLAgreesWithEvaluate
mutate "the old grants route gives administration without what was split off it" internal/permissions/manage.go \
  's.replace("\tperms = WithSplitOff(perms)\n", "")' $perms -run TestEveryWayToAdministerASpaceGivesTheFinerPermissions
mutate "a list from between the splits loses the later one" internal/permissions/split.go \
  's.replace("g := group{broad, splitInSpec[f]}", "g := group{broad, 0}")' $perms -run TestAListFromBeforeASplitGetsWhatWasSplitOff
mutate "a write reads kept facts" internal/permissions/service.go \
  's.replace("\tif m == nil {\n\t\tu, _, _, err := s.loadUser(ctx, q, id)\n\t\treturn u, err\n\t}\n", "")' $perms -run TestAWriteNeverReadsKeptFacts
mutate "anyone reads who holds a role" internal/permissions/roles.go \
  's.replace("([]RoleHolder, int, error) {\n\tif err := s.requireAdministrator(ctx, s.pool, c); err != nil {", "([]RoleHolder, int, error) {\n\tif err := error(nil); err != nil {")' $perms -run TestHoldersOfARoleShowOnlyToAdministrators
mutate "a write may read from a copy that lags" internal/httpapi/admission.go \
  's.replace("if !isRead(r) {\n\t\treturn false\n\t}\n\tif classOf(r) == classHeavy {", "if classOf(r) == classHeavy {")' ./internal/httpapi/ -run TestOnlyListsAndHeavyReadsMayLag
mutate "a helper that does not answer is still offered" internal/httpapi/handlers.go \
  's.replace("s.deps.Exchange.PDFAvailable() && !down[\"pdf\"]", "s.deps.Exchange.PDFAvailable()")' $app -run TestAHelperThatDoesNotAnswerIsShownAndNoLongerOffered
mutate "a viewer is offered to save a changed PDF" internal/attachments/versions.go \
  's.replace("f.MayAddVersion = allowed", "f.MayAddVersion = allowed || true")' $app -run TestOnlySomeoneWhoMayAddFilesIsOfferedToSaveAChangedPDF
mutate_web "any window may pose as a frame" src/components/frame-messages.ts \
  's.replace("!!frame && event.source === frame && event.origin === origin", "!!frame && event.origin === origin")' src/components/frame-messages.test.ts
mutate_web "the viewer may give back something that is not a PDF" src/components/craft-frame.tsx \
  's.replace("return start === PDF_START ? bytes : null;", "return bytes;")' src/components/craft-frame.test.ts
mutate "any setup code works" internal/setup/setup.go \
  's.replace("matches := subtle.ConstantTimeCompare(given, hash) == 1", "matches := len(given) > 0 || subtle.ConstantTimeCompare(given, hash) == 1")' $app -run TestTheSetupScreenRefusesAnyoneWithoutTheCode
mutate "a setup code never expires" internal/setup/setup.go \
  's.replace("if wrong >= MaxWrongTries || !s.now().Before(expiresAt) {", "if wrong >= MaxWrongTries {")' $app -run TestAnExpiredSetupCodeIsRefused
mutate "a setup code can be guessed for ever" internal/setup/setup.go \
  's.replace("if wrong >= MaxWrongTries || !s.now().Before(expiresAt) {", "if !s.now().Before(expiresAt) {")' $app -run TestASetupCodeEndsAfterTooManyWrongTries
mutate "a used setup code stays unused" internal/setup/setup.go \
  's.replace("\tif use {\n", "\tif use && false {\n")' $app -run TestTheSetupStaysClosedEvenIfNoAdministratorIsLeft
mutate "the setup stays open with an administrator" internal/setup/setup.go \
  's.replace("SELECT EXISTS (SELECT 1 FROM global_grants WHERE permission = '"'"'administrator'"'"')\n\t\tOR ", "SELECT false AND EXISTS (SELECT 1 FROM global_grants WHERE permission = '"'"'administrator'"'"')\n\t\tOR ")' $app -run TestTheSetupIsGoneOnceAnAdministratorExists
mutate "the setup form is read before the code" internal/httpapi/handlers_setup.go \
  's.replace("\tif err := s.deps.Setup.Check(r.Context(), in.Code, from); err != nil {", "\tif err := s.deps.Setup.Check(r.Context(), in.Code, from); err != nil && false {")' $app -run TestTheSetupScreenRefusesAnyoneWithoutTheCode
mutate "one address may guess setup codes for ever" internal/httpapi/handlers_setup.go \
  's.replace("\tif !s.setupTries.allow(addressKey(meta.IP)) {", "\tif !s.setupTries.allow(addressKey(meta.IP)) \x26\x26 false {")' $app -run TestOneAddressCannotKeepGuessingSetupCodes
mutate "turning off TOTP lets a session guess the password" internal/httpapi/handlers_identity.go \
  's.replace("\tif !s.loginByAcc.allow(\"pw:\" + PrincipalFrom(r.Context()).User.ID.String()) {", "\tif false {")' $app -run TestTurningOffTOTPCannotBeUsedToGuessThePassword
mutate "a plain address on the network counts as safe" internal/config/config.go \
  's.replace("return !strings.EqualFold(c.PublicURL.Hostname(), \"localhost\")", "return false && !strings.EqualFold(c.PublicURL.Hostname(), \"localhost\")")' ./internal/config/ -run TestAPlainAddressIsWeakOnlyWhenOthersReachIt
mutate "the console keeps quiet about a plain address" internal/httpapi/handlers_console.go \
  's.replace("if s.deps.Config.PlainToOthers() {", "if false {")' $app -run TestTheConsoleWarnsOfAPlainPublicAddressThatOthersReach
mutate "the app listens on every address" compose.yaml \
  's.replace("${KENWERK_BIND:-127.0.0.1}:${KENWERK_PORT:-8080}:8080", "${KENWERK_PORT:-8080}:8080")' $app -run TestEveryPublishedPortListensOnThisMachineByDefault
mutate "a SCIM filter on an attribute nobody reads is ignored" internal/scim/scim.go \
  's.replace("if !slices.Contains(known, attr) {", "if !slices.Contains(known, attr) && false {")' ./internal/scim/ -run TestAFilterIsUnderstoodWholeOrRefused
mutate "many addresses together flood one inbox" internal/httpapi/handlers_people.go \
  's.replace("\tif !s.mayMail(in.Email) {\n\t\ttime.Sleep(forgotAnswerTime)\n\t\tw.WriteHeader(http.StatusAccepted)\n\t\treturn\n\t}\n\tmeta := metaFrom(r)", "\tif false {\n\t\treturn\n\t}\n\tmeta := metaFrom(r)")' $app -run TestResetMailToOnePersonStopsAtALimitFromAnyAddress
mutate "a new second factor goes unmentioned" internal/identity/factors.go \
  's.replace("return s.tellOfChange(ctx, tx, c.UserID)", "return nil")' $app -run TestAPersonIsToldOfEveryChangeToTheirSignIn
mutate "a new password goes unmentioned" internal/identity/users.go \
  's.replace("return s.tellOfChange(ctx, tx, c.UserID)", "return nil")' $app -run TestAPersonIsToldOfEveryChangeToTheirSignIn
mutate "a password set through a reset link goes unmentioned" internal/identity/lifecycle.go \
  's.replace("return s.tellOfChange(ctx, tx, u.ID)", "return nil")' $app -run TestAPersonIsToldOfEveryChangeToTheirSignIn
mutate "a reset by link goes unmentioned" internal/identity/lifecycle.go \
  's.replace("return s.tellOfChange(ctx, tx, u.ID)", "return nil")' $app -run TestAResetMailGoesThroughTheQueueWithItsLinkSealed
mutate "the login flow cookie has no secure prefix" internal/httpapi/server.go \
  's.replace("s.flowCookie = \"__Secure-\" + oidcCookie", "s.flowCookie = oidcCookie")' $app -run TestTheLoginFlowCookieIsSecureByNameOnHTTPS
mutate_collab "a browser names itself in its cursor" presence.mjs \
  's.replace("states.set(clientID, { ...state, user: { id: user.id, name: user.name } });", "")' presence.test.mjs
mutate_collab "a connection without a person keeps its cursor" presence.mjs \
  's.replace("states.delete(clientID);", "")' presence.test.mjs

mutate_web "a shared address may lead anywhere" src/components/editor/shared-clean.ts \
  's.replace("return SAFE_SCHEMES.has(", "return true || SAFE_SCHEMES.has(")' src/components/editor/shared-clean.test.ts
mutate_web "a shared node keeps an attribute it does not have" src/components/editor/shared-clean.ts \
  's.replace("if (!allowed.has(name) || (", "if ((")' src/components/editor/shared-clean.test.ts
mutate_web "a shared link to an unsafe place stays" src/components/editor/shared-clean.ts \
  's.replace("isAddressAttribute(key) && !isSafeAddress(value))) return null;", "isAddressAttribute(key) && !isSafeAddress(value) && false)) return null;")' src/components/editor/shared-clean.test.ts
mutate_web "a shared node the schema does not know stays" src/components/editor/shared-clean.ts \
  's.replace("parent.delete(i, 1);", "")' src/components/editor/shared-clean.test.ts
mutate_web "changes from another client are not cleaned" src/components/editor/shared-clean.ts \
  's.replace("doc.on(\x27afterTransaction\x27, onTransaction);", "")' src/components/editor/shared-clean.test.ts

# Wave O7 (spec 044): the checks before an upgrade, and a refusal to run on a database
# a newer release contracted.
mutate "an older release runs after a contract migration" internal/db/compat.go \
  's.replace("WHERE phase = $1 AND version > $2", "WHERE phase = $1 AND version > $2 AND false")' ./internal/db/ -run TestOlderNodeRefusesADatabaseAfterAContractMigration
mutate "migrate skips the check for a newer contract" internal/db/migrate.go \
  's.replace("if err := CheckCompatible(ctx, conn, migs); err != nil {", "if err := error(nil); err != nil {")' ./internal/db/ -run TestOlderNodeRefusesADatabaseAfterAContractMigration
mutate "a node that does not migrate skips the check" internal/app/upgrade.go \
  's.replace("if err := db.CheckCompatible(ctx, a.pools.For(ctx), a.migrations); err != nil {", "if err := error(nil); err != nil {")' $app -run TestANodeRefusesADatabaseANewerReleaseContracted
mutate "an old PostgreSQL is accepted" internal/db/compat.go \
  's.replace("if number < minPostgresVersion {", "if number < 0 {")' ./internal/db/ -run TestPostgresBelowTheMinimumIsRefused
mutate "a full data folder does not stop an upgrade" internal/app/upgrade.go \
  's.replace("f.freeBytes < minFreeForUpgrade", "f.freeBytes < 0")' $app -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate "a queue that does not answer does not stop an upgrade" internal/app/upgrade.go \
  's.replace("if !f.queueHealthy {", "if false {")' $app -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate "an old backup does not stop an upgrade" internal/app/upgrade.go \
  's.replace("case now.Sub(f.lastBackup) > maxAge:", "case false:")' $app -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate "the checks are skipped before migrating" internal/app/upgrade.go \
  's.replace("Check: a.checkBeforeUpgrade}", "Check: func(context.Context, db.Conn) error { return error(nil) }}")' $app -run TestAnUpgradeWithoutTheBackupTheOperatorAskedForIsRefusedBeforeMigrating
mutate "the backup the operator asked for is never read" internal/app/upgrade.go \
  's.replace("} else if err := readBackupFacts(ctx, conn, &facts); err != nil {", "} else if false {")' $app -run TestAnUpgradeLeavesAMarkerNamingTheLastBackup
mutate "an upgrade leaves no marker" internal/app/upgrade.go \
  's.replace("return markUpgrade(ctx, conn, st, facts.lastBackup, a.maxMigration())", "return nil")' $app -run TestAnUpgradeLeavesAMarkerNamingTheLastBackup
mutate "a restart counts as an upgrade" internal/app/upgrade.go \
  's.replace("if st.PendingExpand == 0 {\n\t\treturn nil\n\t}\n\tif a.cfg.MigrateDatabaseURL", "if st.PendingExpand < 0 {\n\t\treturn nil\n\t}\n\tif a.cfg.MigrateDatabaseURL")' $app -run TestARestartIsNoUpgrade
# Spec 045: blog posts and databases have a create permission of their own.
mutate "a post is made with page creation" internal/permissions/evaluate.go \
  's.replace("\tcase kindPost:\n\t\treturn PostCreate\n", "\tcase kindPost:\n\t\treturn PageCreate\n")' $app -run TestEachKindIsMadeWithItsOwnPermissionAlone
mutate "a database is made with page creation" internal/permissions/evaluate.go \
  's.replace("\tcase kindDatabase:\n\t\treturn DatabaseCreate\n", "\tcase kindDatabase:\n\t\treturn PageCreate\n")' $app -run TestPagesWithoutPostsOrDatabasesCannotMakeEither
mutate "a new item asks for page creation whatever its kind" internal/pages/pages.go \
  's.replace("in.SpaceID, permissions.CreatePermission(in.Kind)); err != nil {", "in.SpaceID, permissions.PageCreate); err != nil {")' $app -run TestPagesWithoutPostsOrDatabasesCannotMakeEither
mutate "below a page a database asks for page creation" internal/pages/pages.go \
  's.replace("at.parent, permissions.CreatePermission(at.kind), uuid.Nil)", "at.parent, permissions.PageCreate, uuid.Nil)")' $app -run TestEachKindIsMadeWithItsOwnPermissionAlone
mutate "turning a page into a post needs only edit" internal/pages/kinds.go \
  's.replace("if made := permissions.CreatePermission(kind); made != permissions.CreatePermission(p.Kind) {", "if made := permissions.CreatePermission(kind); false \x26\x26 made != \"\" {")' $app -run TestTurningAPageIntoAPostAsksForPosts
mutate "a copied item asks for nothing of its kind" internal/pages/tree.go \
  's.replace("\tif err := s.perms.RequireSpace(ctx, tx, c.UserID, plan.spaceID, permissions.CreatePermission(p.Kind)); err != nil {\n\t\treturn Page{}, err\n\t}\n", "")' $app -run TestCopyingADatabaseAsksForDatabasesWhereTheCopyGoes
mutate "a branch moves out without the kinds in it" internal/pages/move.go \
  's.replace("append([]string{permissions.SpaceView}, needed...)", "append([]string{permissions.SpaceView, permissions.PageCreate}, needed[:0]...)")' $app -run TestMovingADatabaseToAnotherSpaceAsksForDatabasesThere
mutate "the migration gives page creators no posts" internal/db/migrations/0070_template_rights.sql \
  's.replace("WHEN '"'"'page.create'"'"' THEN ARRAY['"'"'post.create'"'"', '"'"'database.create'"'"', ", "WHEN '"'"'page.create'"'"' THEN ARRAY['"'"'database.create'"'"', ")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "the migration leaves roles without posts and databases" internal/db/migrations/0041_posts_and_databases.sql \
  's.replace("\nSELECT rbac_split_roles();", "\nSELECT 1;")' $perms -run TestBuiltInRolesMatchTheTemplates
mutate "an older bundle gives page creators no databases" internal/exchange/bundlein.go \
  's.replace("\tpermissions.DatabaseCreate:    4,\n", "\tpermissions.DatabaseCreate:    1,\n")' ./internal/exchange/ -run TestABundleOfVersionThreeGivesWhoeverCreatesPagesPostsAndDatabases
mutate "the page created event forgets its kind" internal/pages/pages.go \
  's.replace("\"parent_id\": in.parent, \"kind\": in.kind}", "\"parent_id\": in.parent}")' $app -run TestThePageCreatedEventSaysWhichKindWasMade
mutate_web "the create menu offers a database to anyone who makes pages" src/create-permission.ts \
  's.replace("if (kind === \x27database\x27) return \x27database.create\x27;", "")' src/create-permission.test.ts

# Wave CR1 (spec 127): one catalogue feeds the create menus, and create_page takes a kind.
mutate_web "the create menu offers a database while that part is off" src/create-catalogue.ts \
  's.replace("scope.databasesOn \x26\x26 mayCreate(scope.can, \x27database\x27)", "mayCreate(scope.can, \x27database\x27)")' src/create-catalogue.test.ts
mutate_web "the create menu offers a page to anyone who may not create pages" src/create-catalogue.ts \
  's.replace("return mayCreate(scope.can, \x27page\x27);", "return true;")' src/create-catalogue.test.ts
mutate_web "the create menu draws a line around a group with nothing in it" src/create-catalogue.ts \
  's.replace("groups.filter((group) => group.length > 0)", "groups")' src/create-catalogue.test.ts
mutate_web "the create menu puts the folder and the link before the kinds" src/create-catalogue.ts \
  's.replace("[[\x27template\x27], [\x27page\x27, \x27database\x27], [\x27folder\x27, \x27link\x27]]", "[[\x27template\x27], [\x27folder\x27, \x27link\x27], [\x27page\x27, \x27database\x27]]")' src/create-catalogue.test.ts
mutate_web "the top bar offers a blog post to anyone who may not write one" src/create-catalogue.ts \
  's.replace("if (extras.blog \x26\x26 mayCreate(scope.can, \x27post\x27)) added", "if (extras.blog) added")' src/create-catalogue.test.ts
mutate_web "the top bar offers a blog post in a space with no blog" src/create-catalogue.ts \
  's.replace("if (extras.blog \x26\x26 mayCreate(scope.can, \x27post\x27)) added", "if (mayCreate(scope.can, \x27post\x27)) added")' src/create-catalogue.test.ts
mutate_web "the top bar offers a new space to anyone who may not make one" src/create-catalogue.ts \
  's.replace("if (extras.canCreateSpace) added", "added")' src/create-catalogue.test.ts

# Wave SX (spec 046): the witness of the audit log outside the database, and the stop
# on password login after 100 wrong passwords in a row (ADR-038, ADR-039).
mutate "a quieter log level drops the witness" internal/app/app.go \
  's.replace("witness: slog.New(alwaysEnabled{log.Handler()})", "witness: log")' $app -run TestTheWitnessLogShowsATailRemovedFromTheDatabase
mutate "no witness line is written" internal/app/ops.go \
  's.replace("a.witness.Info(audit.WitnessMessage, cp.WitnessAttrs()...)", "_ = cp")' $app -run TestTheWitnessLogShowsATailRemovedFromTheDatabase
mutate "checkpoints are daily again" internal/app/ops.go \
  's.replace("checkpointEvery = 5 * time.Minute", "checkpointEvery = 24 * time.Hour")' $app -run TestTheHeadOfTheChainIsSignedEveryFiveMinutes
mutate "a quiet instance signs the same head again" internal/audit/checkpoint.go \
  's.replace("(action == checkpointSignedAction || out.Seq < from)", "(action == \"\" || out.Seq < from)")' $app -run TestNothingNewMeansNoNewCheckpoint
mutate "a removed tail passes the witness" internal/audit/witness.go \
  's.replace("if c.Seq > head {", "if c.Seq > head && head < 0 {")' $app -run TestTheWitnessLogShowsATailRemovedFromTheDatabase
mutate "a forged witness line passes" internal/audit/witness.go \
  's.replace("if !keys.at(c.Seq).Verify(signature.ContextCheckpoint, checkpointMessage(c.Seq, c.Hash), c.Signature) {", "if !keys.at(c.Seq).Verify(signature.ContextCheckpoint, checkpointMessage(c.Seq, c.Hash), c.Signature) \x26\x26 false {")' $app -run TestAForgedWitnessLineIsRefused
mutate "a chain that differs from the witness passes" internal/audit/witness.go \
  's.replace("if !bytes.Equal(chain, c.Hash) {", "if len(chain) < 0 {")' ./internal/audit/ -run TestAChainThatDiffersFromTheWitnessIsNamed
mutate "a broken witness line is skipped" internal/audit/witness.go \
  's.replace("return nil, fmt.Errorf(\"audit: witness line %d cannot be read\", number)", "continue")' ./internal/audit/ -run TestABrokenWitnessLineIsAnError
mutate "checkpoints from before a prune count as damage" internal/audit/witness.go \
  's.replace("if c.Seq <= prunedUpTo {", "if c.Seq <= prunedUpTo && prunedUpTo < 0 {")' ./internal/audit/ -run TestWitnessCheckpointsBeforeAPruneAreSkipped
mutate "audit verify ignores the witness" cmd/kenwerk/main.go \
  's.replace("if res.OK && witness != nil {", "if res.OK && witness == nil {")' ./cmd/kenwerk/ -run TestAuditVerifyComparesTheChainWithTheWitnessLog
mutate "an empty witness log passes" cmd/kenwerk/main.go \
  's.replace("if len(witness) == 0 {", "if len(witness) < 0 {")' ./cmd/kenwerk/ -run TestAuditVerifyRefusesAWitnessLogWithoutCheckpoints
mutate "a hundred wrong passwords stop nothing" internal/identity/identity.go \
  's.replace("THEN now() END", "THEN NULL END")' ./internal/identity/ -run TestAHundredWrongPasswordsStopPasswordLoginAcrossARestart
mutate "the right password opens a stopped account" internal/identity/identity.go \
  's.replace("\tcase locked:\n", "\tcase locked && len(password) < 0:\n")' $app -run TestTheHundredthWrongPasswordStopsPasswordLogin
mutate "the right password leaves the run of wrong ones" internal/identity/identity.go \
  's.replace("if failedInRow > 0 {", "if failedInRow < 0 {")' $app -run TestTheRightPasswordEndsARunOfWrongOnes
mutate "a disabled account counts wrong passwords" internal/identity/identity.go \
  's.replace("if f.known && f.reason == \"bad_password\" {", "if f.known {")' $app -run TestOnlyWrongPasswordsOnALiveAccountCount
mutate "the person is not told of the stop" internal/identity/identity.go \
  's.replace("return s.send(ctx, s.pool, AccountMail{To: f.account.Email, Kind: MailPasswordLocked})", "return nil")' $app -run TestTheHundredthWrongPasswordStopsPasswordLogin
mutate "a new password leaves the stop" internal/identity/users.go \
  's.replace("updated_at = now(),\n\t\t\tfailed_logins_in_row = 0, password_locked_at = NULL`", "updated_at = now()`")' $app -run TestAnAdministratorLiftsTheStopAndANewPasswordDoesToo
mutate "lifting the stop changes nothing" internal/identity/users.go \
  's.replace("UPDATE local_credentials SET failed_logins_in_row = 0, password_locked_at = NULL\n\t\t\tWHERE", "UPDATE local_credentials SET failed_logins_in_row = 0\n\t\t\tWHERE")' $app -run TestAnAdministratorLiftsTheStopAndANewPasswordDoesToo
mutate "anyone can lift the stop" internal/httpapi/handlers_identity.go \
  's.replace("\"POST /api/v1/admin/users/{id}/unlock-password\", admin,", "\"POST /api/v1/admin/users/{id}/unlock-password\", SessionOnly(Authenticated()),")' $app -run TestAnAdministratorLiftsTheStopAndANewPasswordDoesToo
mutate_web "a Word file shows as text" src/components/file-preview.tsx \
  's.replace("const TEXT_FILE = /^(?:text\\/[^;]+|[^/;]+\\/(?:[^;]*\\+)?(?:json|xml|yaml|x-yaml))(?:\\s*;.*)?$/;", "const TEXT_FILE = /^text\\/|json|xml|yaml/;")' src/components/file-preview.test.ts
mutate "the console does not show the stop" internal/identity/users.go \
  's.replace("WHERE c.user_id = u.id AND c.password_locked_at IS NOT NULL),", "WHERE c.user_id = u.id AND c.password_locked_at IS NULL AND false),")' $app -run TestAnAdministratorLiftsTheStopAndANewPasswordDoesToo
# Wave RV8: a password checked behind a session counts toward the stop as at login.
mutate "a wrong password with a session does not count" internal/identity/users.go \
  's.replace("\t\treturn s.countWrongPasswordOfCaller(ctx, c)\n", "\t\treturn errWrongPassword()\n")' $app -run '^(TestAWrongPasswordGivenWithASessionCountsAsAtLogin|TestWrongPasswordsAtLoginAndWhenConfirmingWhoYouAreAddUpToOneStop)$'
mutate "the right password with a session passes the stop" internal/identity/users.go \
  's.replace("\tif locked {\n\t\treturn errWrongPassword()\n", "\tif false {\n\t\treturn errWrongPassword()\n")' $app -run '^(TestTheHundredthWrongPasswordWhenConfirmingWhoYouAreStopsPasswordLogin)$'
mutate "the right password with a session leaves the run" internal/identity/users.go \
  's.replace("\tif failedInRow > 0 {\n", "\tif failedInRow < 0 {\n")' $app -run '^(TestAWrongPasswordGivenWithASessionCountsAsAtLogin)$'
mutate "the person is not told of a stop with a session" internal/identity/users.go \
  's.replace("\t\tu, err := s.GetUser(ctx, tx, c.UserID)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\treturn s.send(ctx, tx, AccountMail{To: u.Email, Kind: MailPasswordLocked})\n", "\t\treturn nil\n")' $app -run '^(TestTheHundredthWrongPasswordWhenConfirmingWhoYouAreStopsPasswordLogin)$'
# Spec 047: the storage limit everywhere, near matches for names, and the floating bars.
mutate "a file in the trash takes no room" internal/attachments/limits.go \
  's.replace("WHERE a.space_id = $1) stored)`", "WHERE a.space_id = $1 AND a.status = \x27active\x27) stored)`")' $app -run TestAFileInTheTrashStillTakesRoomUntilItIsPurged
mutate "a version made current again counts twice" internal/attachments/limits.go \
  's.replace("`(SELECT COALESCE(sum(stored.size), 0)::bigint FROM (SELECT DISTINCT", "`(SELECT COALESCE(sum(stored.size), 0)::bigint FROM (SELECT ALL")' $app -run TestAVersionMadeCurrentAgainCountsItsStoredFileOnce
mutate "a copy stores files without room" internal/attachments/attachments.go \
  's.replace("\tif err := requireRoomForCopy(ctx, tx, from, spaceID); err != nil {\n\t\treturn nil, err\n\t}\n", "")' $app -run 'TestEveryWayThatCopiesFilesIntoAFullSpaceIsRefusedWhole|TestALargeCopyReportsThePagesWhoseFilesNoLongerFit'
mutate "a branch moves into a full space" internal/attachments/attachments.go \
  's.replace("\tif err := requireRoom(ctx, tx, spaceID, size); err != nil {\n\t\treturn err\n\t}\n\t_, err := tx.Exec", "\t_ = size\n\t_, err := tx.Exec")' $app -run TestABranchMovesIntoAFullSpaceOnlyWithRoomForItsFiles
mutate "saving as a template makes the template before the refusal" internal/templates/templates.go \
  's.replace("s.pages.RequireRoomForFiles(ctx, pageID, detail.SpaceID)", "error(nil)")' $app -run TestEveryWayThatCopiesFilesIntoAFullSpaceIsRefusedWhole
mutate "the Files screen ignores a name long enough for near matches" internal/attachments/versions.go \
  's.replace("` AND (` + fileNameWords + ` OR ` + pastWords(f.Name, \"$9\", \"$10\") + `)` + filters", "filters")' $app -run TestTheFilesScreenFiltersAndOffersOnlyWhatMayBeSeen
mutate "a dialog is told the files fit when they do not" internal/attachments/limits.go \
  's.replace("return !limited || size <= left, nil", "return !limited || size <= left || true, nil")' $app -run 'TestTheCopyDialogIsWarnedWhenTheFilesDoNotFit|TestABranchMovesIntoAFullSpaceOnlyWithRoomForItsFiles'
mutate "an upgrade starts without pg_trgm" internal/app/upgrade.go \
  's.replace("\tcase extensionMissing:\n", "\tcase -1:\n")' ./internal/app/ -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate "a typed underscore matches any letter" internal/search/words.go \
  's.replace(", `_`, `\\_`)", ")")' ./internal/search/ -run TestTypedSignsBecomeLettersInALikePattern
mutate "two letters look for near titles" internal/search/words.go \
  's.replace("return n >= minNearRunes && n <= maxNearRunes", "return n >= 0 && n <= maxNearRunes")' $app -run TestTheNearestTitleComesFirstAndShortTypingFindsNoNearMatch
mutate "four letters look for typos" internal/search/words.go \
  's.replace("minTypoRunes = 5", "minTypoRunes = 3")' $app -run TestTheNearestTitleComesFirstAndShortTypingFindsNoNearMatch
mutate "near titles are sorted by date alone" internal/search/words.go \
  's.replace("ORDER BY word_similarity(lower(@text), lower(w.title)) DESC, w.updated_at DESC", "ORDER BY w.updated_at DESC")' $app -run TestTheNearestTitleComesFirstAndShortTypingFindsNoNearMatch
mutate "a title that holds the typed text is not found" internal/search/words.go \
  's.replace("if err := p.addAll(ctx, p.sql.titles, containsTier); err != nil {", "if err := error(nil); err != nil {")' $app -run TestTitlesThatHoldTheTypedTextOrANearWordComeAfterTheWords
mutate "a typo in a title stands before a word in the text" internal/search/words.go \
  's.replace("if typos && q.Quick {", "if typos {")' $app -run TestTitlesThatHoldTheTypedTextOrANearWordComeAfterTheWords
mutate "the typo threshold lets other words through" internal/search/words.go \
  's.replace("const NearThreshold = \"0.4\"", "const NearThreshold = \"0.1\"")' $app -run TestTheThresholdFindsTheTyposAndLeavesTheDecoys
# Wave FX10: the index of words is asked once a search, even with the statistics of a small space.
mutate "the index of words is asked again for every page" internal/search/words.go \
  's.replace("WITH h AS MATERIALIZED (", "WITH h AS NOT MATERIALIZED (")' ./internal/search/ -run '^TestTheIndexOfWordsIsAskedOnceWhateverTheStatistics$'
mutate "the Files screen orders names by date alone" internal/attachments/versions.go \
  's.replace("ORDER BY ` + fileNameWords + ` DESC, ` + nearNameOrder", "ORDER BY a.updated_at DESC, ` + nearNameOrder")' $app -run TestAFileNameIsFoundTheSameWayInTheBoxAndOnTheFilesScreen
mutate "the box finds no near file names" internal/attachments/attachments.go \
  's.replace("len(found) >= limit || !search.NearLength(text)", "len(found) >= 0")' $app -run TestAFileNameIsFoundTheSameWayInTheBoxAndOnTheFilesScreen
mutate_web "a floating bar shows in a code block" src/components/editor/floating-bars.tsx \
  's.replace("  if (facts.inCode) return null;\n", "")' src/components/editor/floating-bars.test.ts
mutate_web "a new shared draft notes no version, so it agrees with any" src/components/editor/together.tsx \
  's.replace("meta.set(BASE_KEY, from.version);", "")' src/components/editor/shared-base.test.ts
mutate_web "a shared draft trusts a noted value that is not a version" src/components/editor/together.tsx \
  's.replace("typeof noted === '"'"'number'"'"' && Number.isInteger(noted) && noted >= 0", "typeof noted === '"'"'number'"'"'")' src/components/editor/shared-base.test.ts
mutate_web "a publish of a shared draft builds on the version the editor was opened at" src/components/editor/together.tsx \
  's.replace("base_version: together ? sharedBase(together.doc) : draftBase,", "base_version: draftBase,")' src/components/editor/shared-base.test.ts
mutate_web "a publish of a shared draft replaces a newer version unasked" src/components/editor/together.tsx \
  's.replace("overwrite: over === '"'"'replace'"'"',", "overwrite: over === '"'"'replace'"'"' || together !== null,")' src/components/editor/shared-base.test.ts
mutate_web "a publish of a shared draft notes no version" src/components/editor/together.tsx \
  's.replace("doc.getMap(META_KEY).set(BASE_KEY, version);", "")' src/components/editor/shared-base.test.ts
mutate_web "the editor notes no version after a publish of the shared draft" src/components/editor/together.tsx \
  's.replace("if (together) noteSharedBase(together.doc, made.current_version);", "")' src/components/editor/shared-base.test.ts
mutate_web "a publish of the shared draft does not say it is one" src/components/editor/together.tsx \
  's.replace("shared_draft: together !== null,", "shared_draft: false,")' src/components/editor/shared-base.test.ts
mutate_web "a floating bar shows without a selection" src/components/editor/floating-bars.tsx \
  's.replace("if (facts.node !== null || facts.empty) return", "if (facts.node !== null) return")' src/components/editor/floating-bars.test.ts
mutate_web "a touch screen gets the bar over its own menu" src/components/editor/floating-bars.tsx \
  's.replace("placement: coarse ? (\x27bottom\x27 as const) : (\x27top\x27 as const),", "placement: \x27top\x27 as const,")' src/components/editor/floating-bars.test.ts
mutate_web "the bar may cover the sticky row" src/components/editor/floating-bars.tsx \
  's.replace("options.flip.padding.top = keepOut + EDGE;", "")' src/components/editor/floating-bars.test.ts
mutate_web "the arrow keys ignore a right-to-left page" src/components/editor/roving-focus.ts \
  's.replace("return rightToLeft ? previous : next;", "return next;")' src/components/editor/floating-bars.test.ts

# Spec 049: editing a database has its own permission, people hold several roles, combinations
# nobody named have short names, and an upgrade asks for a recent backup.
mutate "a database is edited with page.edit" internal/permissions/evaluate.go \
  's.replace("if p != nil && p.Kind == kindDatabase {", "if false {")' $perms -run TestDatabasesAndPagesAreEditedApart
mutate "page.edit ignores the kind of the item" internal/permissions/evaluate.go \
  's.replace("perm := spaceEditPermission(in.Page)", "perm := PageEdit")' $perms -run TestDatabasesAndPagesAreEditedApart
mutate "an edit restriction does not stop editing a database" internal/permissions/evaluate.go \
  's.replace("ActionAttachmentDelete, PageMoveOut, DatabaseEdit:", "ActionAttachmentDelete, PageMoveOut:")' $perms -run TestMatrixEvaluate
mutate "database.edit is not split off page.edit in Go" internal/permissions/evaluate.go \
  's.replace("\tDatabaseEdit:      PageEdit,\n", "")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "the built-in editor cannot edit databases" internal/permissions/manage.go \
  's.replace("PostCreate, DatabaseCreate,\n\t\tDatabaseEdit, TemplatePropose},", "PostCreate, DatabaseCreate, TemplatePropose},")' $perms -run TestBuiltInRolesMatchTheTemplates
mutate "the editable list ignores the kind" internal/db/migrations/0078_credential_limits.sql \
  's.replace("AND CASE WHEN p.kind = '"'"'database'"'"'", "AND CASE WHEN false")' $perms -run TestDatabasesAndPagesAreEditedApart
mutate "database.edit is not split off page.edit in SQL" internal/db/migrations/0070_template_rights.sql \
  's.replace("WHEN '"'"'page.edit'"'"' THEN ARRAY['"'"'page.move_out'"'"', '"'"'database.edit'"'"', ", "WHEN '"'"'page.edit'"'"' THEN ARRAY['"'"'page.move_out'"'"', ")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "the migration gives editors no database editing" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("\nSELECT rbac_split_roles_from(", "\nSELECT 1, (")' $perms -run TestBuiltInRolesMatchTheTemplates
mutate "the migration runs every earlier split again" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("UPDATE roles SET permissions = ARRAY(SELECT DISTINCT p FROM unnest(permissions || finer) p ORDER BY 1),", "UPDATE roles SET permissions = rbac_with_split_off(permissions || finer),")' $perms -run TestTheMigrationAddsOnlyDatabaseEditing
mutate "a bundle from before the split gives no database editing" internal/exchange/bundlein.go \
  's.replace("permissions.DatabaseEdit:      5,", "permissions.DatabaseEdit:      1,")' ./internal/exchange/ -run TestEverySplitPermissionKnowsTheBundleVersionThatHoldsIt
mutate "one permission is called permissions" internal/permissions/roles.go \
  's.replace("if permissionCount == 1 {", "if permissionCount < 1 {")' $perms -run TestUnnamedRoleNamesAreShortAndTheSameInGoAndSQL
mutate "the database names one permission permissions" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("CASE WHEN perms = 1 THEN '"'"' permission)'"'"' ELSE '"'"' permissions)'"'"' END", "'"'"' permissions)'"'"'")' $perms -run TestUnnamedRoleNamesAreShortAndTheSameInGoAndSQL
mutate "a combination is named after its cut list again" internal/db/migrations/0081_role_for_one_at_a_time.sql \
  's.replace("VALUES (found, sc, rbac_free_unnamed_name(sc, cardinality(wanted)),", "VALUES (found, sc, left('"'"'Custom: '"'"' || rbac_words(wanted), 90),")' $perms -run TestUnnamedRoleNamesAreShortAndTheSameInGoAndSQL
mutate "every combination gets number zero" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("0) + 1", "0) + 0")' $perms -run TestUnnamedRoleNamesAreShortAndTheSameInGoAndSQL
mutate "combinations named before keep the cut list" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("WHERE builtin IS NULL AND name LIKE '"'"'Custom: %'"'"'", "WHERE false AND name LIKE '"'"'Custom: %'"'"'")' $perms -run TestCombinationsNamedBeforeGetTheShortName
mutate "a name an administrator gave is renamed" internal/db/migrations/0044_database_edit_and_role_names.sql \
  's.replace("          AND description = '"'"'Made from permissions that were given one by one.'"'"'\n", "\n")' $perms -run TestCombinationsNamedBeforeGetTheShortName
mutate "no role is marked unnamed" internal/permissions/roles.go \
  's.replace("\t_, v.Unnamed = unnamedNumber(v.Name)\n", "")' $perms -run TestUnnamedRoleNamesAreShortAndTheSameInGoAndSQL
mutate "the count in an unnamed name goes stale" internal/permissions/roles.go \
  's.replace("unnamed && changed && in.Name == r.Name {", "false && unnamed && changed && in.Name == r.Name {")' $perms -run TestAnUnnamedRoleKeepsItsCountTrue
mutate "an upgrade asks for no backup unless told" internal/config/config.go \
  's.replace("l.note(key, defaultUpgradeBackupMaxAge.String())\n\t\treturn defaultUpgradeBackupMaxAge", "l.note(key, defaultUpgradeBackupMaxAge.String())\n\t\treturn 0")' ./internal/config/ -run TestTheBackupAgeForAnUpgradeIsADayByDefaultAndOffOnlyOnPurpose
mutate "off does not switch the backup check off" internal/config/config.go \
  's.replace("if strings.EqualFold(strings.TrimSpace(v), backupOff) {", "if false {")' ./internal/config/ -run TestTheBackupAgeForAnUpgradeIsADayByDefaultAndOffOnlyOnPurpose
mutate "an age of zero switches the backup check off" internal/config/config.go \
  's.replace("case err != nil || d <= 0:", "case err != nil || d < 0:")' ./internal/config/ -run TestTheBackupAgeForAnUpgradeIsADayByDefaultAndOffOnlyOnPurpose
mutate "the refusal does not say how to go on" internal/app/upgrade.go \
  's.replace("\"or set KENWERK_UPGRADE_BACKUP_MAX_AGE=off to upgrade without one\"", "\"or switch the check off\"")' $app -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate_web "adding a role takes the others away" src/views/access-roles.tsx \
  's.replace("return held.includes(added) ? held : [...held, added];", "return [added];")' src/views/access-roles.test.ts
mutate_web "taking one role away takes them all" src/views/access-roles.tsx \
  's.replace("return held.filter((id) => id !== removed);", "return [];")' src/views/access-roles.test.ts
# Spec 050: work that holds a connection never waits for a second one, every wait of a
# request for a connection has a limit, and the feed, the bell and file search ask the
# permission rule about few pages.
mutate "a new space reads the instance through a second connection" internal/features/features.go \
  's.replace("v, err := s.InstanceIn(ctx, tx)", "v, err := s.Instance(ctx)")' ./internal/features/ -run TestStartingASpaceReadsTheDefaultsThroughItsOwnTransaction
mutate "a wait for a connection has no limit" internal/db/db.go \
  's.replace("bounded, cancel := context.WithTimeoutCause(ctx, watch.limit, errAcquireLimit)", "bounded, cancel := context.WithTimeoutCause(ctx, watch.limit*100000, errAcquireLimit)")' ./internal/db/ -run TestAWaitForAConnectionGivesUpAtTheLimitOfItsRequest
mutate "a wait that ran out is not noted" internal/db/db.go \
  's.replace("acquireLimitKey{}).(*limitWatch); ok {\n\t\t\twatch.ranOut.Store(true)", "acquireLimitKey{}).(*limitWatch); ok {\n\t\t\twatch.ranOut.Store(false)")' ./internal/db/ -run TestAWaitForAConnectionGivesUpAtTheLimitOfItsRequest
mutate "requests wait for a connection without a limit" internal/httpapi/server.go \
  's.replace("\t\twithAcquireLimit,\n", "")' $app -run TestARequestOnAFullPoolIsToldBusyInTime
mutate "a request on a full pool is not told busy" internal/httpapi/server.go \
  's.replace("case db.AcquireRanOut(r.Context()):", "case false:")' $app -run TestARequestOnAFullPoolIsToldBusyInTime
mutate "the feed shows an older version of a page" internal/feed/feed.go \
  's.replace("AND NOT EXISTS (SELECT 1 FROM page_versions n WHERE n.page_id = v.page_id AND n.number > v.number AND NOT n.silent", "AND NOT EXISTS (SELECT 1 FROM page_versions n WHERE false")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "the feed shows pages the reader may not see" internal/feed/feed.go \
  's.replace("AND ` + visible(\"v.page_id\", spaces) + `", "AND ($8::uuid[] IS NULL OR true)")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "popular leaves out pages with only reactions" internal/feed/feed.go \
  's.replace("WHERE r.target_type = \x27page\x27 AND r.created_at", "WHERE r.target_type = \x27none\x27 AND r.created_at")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "popular shows pages the reader may not see" internal/feed/feed.go \
  's.replace("FROM counted v\n\t\tWHERE ` + visible(\"v.page_id\", \"$6\") + `", "FROM counted v\n\t\tWHERE ($6::uuid[] IS NULL OR true)")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "the bell counts rows about hidden pages" internal/notify/list.go \
  's.replace("SELECT v.page_id FROM perm_visible_pages($1, $2) v\n", "SELECT v.page_id FROM (SELECT id AS page_id FROM pages) v\n")' $app -run TestWatchersHearOnceAndLosingAccessEndsIt
mutate "an IP address is taken as the public address" internal/config/config.go \
  's.replace("case isAddress(u.Hostname()):", "case false && isAddress(u.Hostname()):")' ./internal/config/ -run TestAnIPAddressIsRefusedAsThePublicAddress

# Spec 051: the installation watches itself. Every threshold of the health checks, the guard
# that refuses files on a nearly full disk, the cleaner, and doctor.
health=./internal/health/
mutate "files are refused at exactly 2% free" internal/health/health.go \
  's.replace("percentFree(free, total) < uint64(level)", "percentFree(free, total) <= uint64(level)")' $health -run TestADiskAtTwoPercentWarnsButStillTakesFiles
mutate "an unknown disk size refuses files" internal/health/health.go \
  's.replace("return total > 0 && percentFree", "return total >= 0 \x26\x26 percentFree")' $health -run TestADiskOfUnknownSizeNeverWarnsAndNeverRefuses
mutate "a disk at 10% free warns" internal/health/health.go \
  's.replace("case percent < uint64(f.Thresholds.warnPercent()):", "case percent <= uint64(f.Thresholds.warnPercent()):")' $health -run TestADiskAtTenPercentIsFine
mutate "growth equal to the free room warns" internal/health/health.go \
  's.replace("uint64(f.Growth30d) > f.DiskFree:", "uint64(f.Growth30d) >= f.DiskFree:")' $health -run TestADiskThatAMonthOfGrowthWouldFillWarns
mutate "growth that is not known warns" internal/health/health.go \
  's.replace("case f.GrowthKnown \x26\x26 f.Growth30d > 0", "case f.Growth30d > 0")' $health -run TestGrowthThatIsNotKnownYetNeverWarns
mutate "no backup noted is fine" internal/health/health.go \
  's.replace("if f.LastBackup.IsZero() {\n\t\treturn check(\"backup\", Warn", "if false {\n\t\treturn check(\"backup\", Warn")' $health -run TestNoBackupNotedWarns
mutate "a backup of exactly 26 hours warns" internal/health/health.go \
  's.replace("if age > BackupDueWithin(f.BackupInterval) {", "if age >= BackupDueWithin(f.BackupInterval) {")' $health -run TestABackupOfTwentySixHoursIsStillFine
mutate "a contract migration of exactly a day warns" internal/health/health.go \
  's.replace("f.Now.Sub(f.LastMigrationAt) > f.ContractGrace+ContractWaitWarnAfter", "f.Now.Sub(f.LastMigrationAt) >= f.ContractGrace+ContractWaitWarnAfter")' $health -run TestAContractMigrationWaitingMoreThanADayWarns
mutate "an event stuck in the outbox is only a warning" internal/health/health.go \
  's.replace("case f.OutboxStuck > 0:", "case false:")' $health -run TestAnEventStuckInTheOutboxIsAProblem
mutate "failed jobs are fine" internal/health/health.go \
  's.replace("case f.FailedJobs7d > 0 || f.EventFailures > 0:", "case f.EventFailures > 0:")' $health -run TestFailedJobsOrEventsWarn
mutate "no mail server is fine" internal/health/health.go \
  's.replace("case !f.MailConfigured:", "case false:")' $health -run TestMailThatIsOffOrFailingWarns
mutate "a stopped password login is fine" internal/health/health.go \
  's.replace("if f.PasswordStops > 0 {", "if false {")' $health -run TestAnAccountWhosePasswordLoginStoppedWarns
mutate "a release of exactly 60 days warns" internal/health/health.go \
  's.replace("if age > ReleaseWarnAfter {", "if age >= ReleaseWarnAfter {")' $health -run TestAReleaseOlderThanSixtyDaysWarns
mutate "the guard lets every file through" internal/storage/guard.go \
  's.replace("\tif g.Refusing(ctx) {\n\t\treturn Object{}, errNoRoom", "\tif false {\n\t\treturn Object{}, errNoRoom")' ./internal/storage/ -run TestAStoreBelowTwoPercentRefusesFilesWithNoRoom
mutate "the guard reads the disk on every file" internal/storage/guard.go \
  's.replace("g.now().Sub(g.readAt) >= roomFreshFor", "g.now().Sub(g.readAt) >= 0")' ./internal/storage/ -run TestTheRoomIsReadAtMostEveryThirtySeconds
mutate "a refused file is a bad request" internal/httpapi/handlers_content.go \
  's.replace("\tcase apperr.KindNoRoom:\n\t\treturn http.StatusInsufficientStorage\n", "")' $app -run TestANearlyFullDiskRefusesFilesButTextStillSaves
mutate "a nearly full disk leaves no note on readyz" internal/app/health.go \
  's.replace("if a.guard != nil \x26\x26 a.guard.Refusing(ctx) {", "if false {")' $app -run TestANearlyFullDiskRefusesFilesButTextStillSaves
mutate "readyz drops its notes" internal/httpapi/server.go \
  's.replace("len(list) > 0 {", "len(list) > 99 {")' $app -run TestANearlyFullDiskRefusesFilesButTextStillSaves
mutate "the health page takes any event for a backup" internal/app/health.go \
  's.replace("FROM audit_events WHERE action = $1 ORDER BY seq DESC LIMIT 1", "FROM audit_events WHERE action <> $1 ORDER BY seq DESC LIMIT 1")' $app -run TestTheHealthPageShowsTheBackupAndTheDisk

# Spec 075, wave CS1: the console shows what runs the installation, and sets the log level for a
# while and the disk thresholds. Each bound, each guard, the witness report and the debug log.
settings=./internal/settings/
mutate "the refuse threshold at the warn level is accepted" internal/settings/runtime.go \
  's.replace("if warn, refuse := h.Levels(); refuse >= warn {", "if warn, refuse := h.Levels(); refuse > warn {")' $settings -run TestTheDiskThresholdsKeepToTheirBounds
mutate "a warn threshold below 5% is accepted" internal/settings/runtime.go \
  's.replace("h.DiskWarnPercent < minDiskWarnPercent ||", "h.DiskWarnPercent < minDiskWarnPercent-1 ||")' $settings -run TestTheDiskThresholdsKeepToTheirBounds
mutate "a warn threshold above 50% is accepted" internal/settings/runtime.go \
  's.replace("h.DiskWarnPercent > maxDiskWarnPercent)", "h.DiskWarnPercent > maxDiskWarnPercent+1)")' $settings -run TestTheDiskThresholdsKeepToTheirBounds
mutate "a refuse threshold above 10% is accepted" internal/settings/runtime.go \
  's.replace("h.DiskRefusePercent > maxDiskRefusePercent)", "h.DiskRefusePercent > maxDiskRefusePercent+1)")' $settings -run TestTheDiskThresholdsKeepToTheirBounds
mutate "lower disk thresholds are an ordinary change" internal/settings/runtime.go \
  's.replace("if (warn < storedWarn || refuse < storedRefuse) \x26\x26 !c.Confirmed {", "if (warn < storedWarn-100 || refuse < storedRefuse) \x26\x26 !c.Confirmed {")' $settings -run TestLowerDiskThresholdsNeedAConfirmedChange
mutate "a quieter log level is an ordinary change" internal/settings/runtime.go \
  's.replace("if levelOf(o.Level) > configured \x26\x26 !c.Confirmed {", "if false \x26\x26 !c.Confirmed {")' $settings -run TestAQuieterLogLevelNeedsAConfirmedChange
mutate "a log level holds for any number of hours" internal/settings/runtime.go \
  's.replace("if !slices.Contains(LogHours, r.Hours) {", "if r.Hours < 1 {")' $settings -run TestALogOverrideKeepsToItsLevelsAndHours
mutate "the log level never ends" internal/settings/runtime.go \
  's.replace("if o == nil || !now.Before(o.Until) ||", "if o == nil ||")' $settings -run TestALogOverrideEndsByItsTimeAndHoldsOnlyForItsNodes
mutate "a log level for one node holds on every node" internal/settings/runtime.go \
  's.replace("(o.Node != \"\" \x26\x26 o.Node != node)", "false")' $settings -run TestALogOverrideEndsByItsTimeAndHoldsOnlyForItsNodes
mutate "the store refuses at the default level only" internal/storage/guard.go \
  's.replace("health.RefusesAt(g.free, g.total, g.refuseLevel())", "health.RefusesAt(g.free, g.total, 0)")' $app -run TestTheDiskThresholdsAreBoundedAndFollowed
mutate "the backup line ignores the schedule" internal/health/health.go \
  's.replace("return interval + BackupLateBy", "return BackupWarnAfter")' $health -run TestTheBackupLineFollowsTheSchedule
mutate "a failed witness report is fine" internal/health/health.go \
  's.replace("case f.WitnessReported \x26\x26 !f.WitnessOK:", "case false:")' $health -run TestAFailedWitnessComparisonIsAProblem
mutate "a witness report of exactly eight days warns" internal/health/health.go \
  's.replace("f.Now.Sub(f.WitnessAt) > WitnessWarnAfter:", "f.Now.Sub(f.WitnessAt) >= WitnessWarnAfter:")' $health -run TestAWitnessReportOlderThanEightDaysWarns
mutate "the witness report says OK on a mismatch" cmd/kenwerk/main.go \
  's.replace("return audit.WitnessCheck{OK: compared.OK,", "return audit.WitnessCheck{OK: true,")' ./cmd/kenwerk/ -run TestAuditVerifyReportsTheWitnessComparison
mutate "the audit area hides an unendorsed key" internal/audit/console.go \
  's.replace("Endorsed: k.endorsed(roots, sw),", "Endorsed: true,")' ./internal/audit/ -run TestTheAuditOverviewNamesTheCheckpointAndTheKeys
mutate "a tracing header is shown" internal/config/console.go \
  's.replace("\t\treturn endpointShown(value)\n\t}\n\treturn \"(set)\"", "\t\treturn endpointShown(value)\n\t}\n\treturn value")' ./internal/config/ -run TestTheTracingVariablesShowWithoutCredentials
mutate "a tracing endpoint keeps its user and query" internal/config/console.go \
  's.replace("return (\x26url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()", "return u.String()")' ./internal/config/ -run TestTheTracingVariablesShowWithoutCredentials
mutate "a value changed after the start is not marked" internal/config/console.go \
  's.replace("if !found || was != s {", "if !found {")' ./internal/config/ -run TestASettingChangedAfterTheStartIsMarked
mutate "a quieter log level needs no system administrator" internal/httpapi/handlers_installation.go \
  's.replace("\"PUT /api/v1/admin/log-level/confirmed\", Sensitive(Permission(identity.PermSystemAdministrator))", "\"PUT /api/v1/admin/log-level/confirmed\", Sensitive(Permission(identity.PermAdministrator))")' $app -run TestAnAdministratorCannotMakeTheInstallationQuieterOrFuller
mutate "a quieter log level needs no second factor" internal/httpapi/handlers_installation.go \
  's.replace("\tif !s.confirmSecondFactor(w, r, in.Code) {\n\t\treturn\n\t}\n\to, err :=", "\to, err :=")' $app -run TestASystemAdministratorConfirmsAQuieterLevelWithASecondFactor
mutate "a token reads an area that stays in the browser" internal/httpapi/handlers_installation.go \
  's.replace("r.HandleFunc(\"GET /api/v1/admin/audit-overview\", admin,", "r.HandleFunc(\"GET /api/v1/admin/audit-overview\", Permission(identity.PermAdministrator),")' $app -run TestATokenWithoutAdminSystemReachesNoAreaOfTheInstallation
mutate "lower disk thresholds need no confirmed change" internal/httpapi/handlers_console.go \
  's.replace("settings.SectionBackups, settings.SectionHealth,", "settings.SectionBackups,")' $app -run TestASystemAdministratorConfirmsAQuieterLevelWithASecondFactor
mutate "the debug log writes the query of a request" internal/httpapi/middleware.go \
  's.replace("\"path\", loggedPath(r.URL.Path),", "\"path\", r.URL.RequestURI(),")' $app -run TestDebugLogsNoSecretOrTitleAndErrorKeepsTheWitness

# Spec 077, wave RV7: witness reports are recorded by the owner of the tables, and the summary's
# disk warning follows the health setting.
mutate "the application role records a witness report" internal/db/db.go \
  's.replace("\"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON audit_witness_checks FROM \"", "\"REVOKE UPDATE, DELETE, TRUNCATE ON audit_witness_checks FROM \"")' ./internal/audit/ -run TestOnlyTheOwnerOfTheTablesRecordsAWitnessReport
mutate "a witness report of another role is shown" internal/audit/console.go \
  's.replace("WHERE w.recorded_by = (", "WHERE w.recorded_by <> \x27-\x27 OR w.recorded_by = (")' ./internal/audit/ -run TestAWitnessReportOfAnotherRoleIsNotShown
mutate "a witness report keeps the role its insert names" internal/db/migrations/0067_witness_reports_by_owner.sql \
  's.replace("NEW.recorded_by := current_user;", "NEW.recorded_by := COALESCE(NULLIF(NEW.recorded_by, \x27\x27), current_user);")' ./internal/audit/ -run TestTheDatabaseStampsTheRoleAndTimeOfAWitnessReport
mutate "a witness report keeps the time its insert names" internal/db/migrations/0067_witness_reports_by_owner.sql \
  's.replace("  NEW.checked_at := now();\n", "")' ./internal/audit/ -run TestTheDatabaseStampsTheRoleAndTimeOfAWitnessReport
mutate "audit verify records its report with the application role" cmd/kenwerk/main.go \
  's.replace("recordWitnessReport(ctx, reportURL,", "recordWitnessReport(ctx, cfg.DatabaseURL+reportURL[:0],")' ./cmd/kenwerk/ -run TestAuditVerifyReportsAsTheOwnerOfTheTables
mutate "audit verify reports without the owner of the tables" cmd/kenwerk/main.go \
  's.replace("\tif errors.Is(err, errNoOwner) {\n\t\treturn \"\", errNoReportOwner\n\t}\n", "\tif errors.Is(err, errNoOwner) {\n\t\treturn cfg.DatabaseURL, nil\n\t}\n")' ./cmd/kenwerk/ -run TestAuditVerifyReportsAsTheOwnerOfTheTables
mutate "the summary warns of the disk at the default level only" internal/console/console.go \
  's.replace("return percent, percent < warnPercent", "return percent, percent < health.DiskWarnPercent")' ./internal/console/ -run TestDiskNearlyFullFollowsTheWarnLevelOfTheHealthSettings
mutate "the summary is not told the warn level" internal/app/app.go \
  's.replace("console.NewService(a.pools, a.store, func() int { return a.thresholds().DiskWarnPercent })", "console.NewService(a.pools, a.store, func() int { return 0 })")' $app -run TestTheDiskThresholdsAreBoundedAndFollowed
mutate "the growth is measured from the newest sample" internal/app/health.go \
  's.replace("WHERE taken_at <= now() - make_interval(secs => $2)", "WHERE taken_at >= now() - make_interval(secs => $2)")' $app -run TestTheDatabaseGrowthComesFromTheHourlySamples
mutate "the cleaner keeps finished jobs" internal/app/health.go \
  's.replace("status = \x27done\x27 AND finished_at < now()", "status = \x27done\x27 AND finished_at > now()")' $app -run TestTheCleanerRemovesOnlyOldFinishedWork
mutate "failed mail goes as soon as sent mail" internal/app/health.go \
  's.replace("status = \x27failed\x27 AND created_at < now() - make_interval(secs => $1)\", keepFailedWork}", "status = \x27failed\x27 AND created_at < now() - make_interval(secs => $1)\", keepFinishedWork}")' $app -run TestTheCleanerRemovesOnlyOldFinishedWork
mutate "the cleaner keeps nodes that are gone" internal/app/health.go \
  's.replace("DELETE FROM nodes WHERE last_seen_at < now()", "DELETE FROM nodes WHERE last_seen_at > now()")' $app -run TestTheCleanerRemovesOnlyOldFinishedWork
mutate "doctor passes with a problem" cmd/kenwerk/doctor.go \
  's.replace("\tif problems > 0 {\n\t\treturn errDoctorFound", "\tif false {\n\t\treturn errDoctorFound")' ./cmd/kenwerk/ -run TestDoctorFailsWhenTheKeyIsMissing
mutate "doctor forgets a key it cannot read" cmd/kenwerk/doctor.go \
  's.replace("if !doctorKeys(ctx, cfg, stdout) {", "if false \x26\x26 !doctorKeys(ctx, cfg, stdout) {")' ./cmd/kenwerk/ -run TestDoctorFailsWhenTheKeyIsMissing

# Spec 053: upgrades made stronger.
db=./internal/db/
mutate "a migration runs without a time limit" internal/db/migrate.go \
  's.replace("SET LOCAL statement_timeout = %d", "SET LOCAL statement_timeout = 0 -- %d")' $db -run TestAMigrationThatRunsTooLongIsStoppedAndRolledBack
mutate "the header of a migration gives it no more time" internal/db/migrate.go \
  's.replace("\tif m.StatementTimeout > 0 {\n\t\treturn m.StatementTimeout", "\tif false {\n\t\treturn m.StatementTimeout")' $db -run TestTheHeaderGivesAMigrationMoreTime
mutate "a file without a transaction runs in one" internal/db/migrate.go \
  's.replace("\t\tif m.NoTransaction {\n\t\t\terr = applyAlone", "\t\tif false {\n\t\t\terr = applyAlone")' $db -run TestAConcurrentIndexIsBuiltOutsideATransaction
mutate "an index left invalid passes" internal/db/migrate.go \
  's.replace("\tif len(invalid) == 0 {\n\t\treturn runErr", "\tif true {\n\t\treturn runErr")' $db -run TestAnIndexLeftInvalidIsNamed
# Wave LT2: two transactions making the same new role take turns.
mutate "SQL: two makers of one new role race" internal/db/migrations/0081_role_for_one_at_a_time.sql \
  's.replace("    PERFORM pg_advisory_xact_lock(hashtext(", "    PERFORM (")' $db -run TestTwoTransactionsAskingForTheSameNewRoleGetOneRole
mutate "a file without a transaction may hold two statements" internal/db/migrate.go \
  's.replace("statementCount(m.SQL) != 1", "statementCount(m.SQL) < 1")' $db -run TestHeadersThatMakeNoSenseAreRefused
mutate "any word after transaction means none" internal/db/migrate.go \
  's.replace("; value != \"none\" {", "; value == \"\" \x26\x26 false {")' $db -run TestHeadersThatMakeNoSenseAreRefused
mutate "a new column type passes the rewrite check" internal/db/lint.go \
  's.replace("\t\tcase newType.MatchString(code):", "\t\tcase false:")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "SET NOT NULL passes the rewrite check" internal/db/lint.go \
  's.replace("\t\tcase setNotNull.MatchString(code):", "\t\tcase false:")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "a volatile default passes the rewrite check" internal/db/lint.go \
  's.replace("\t\tcase volatileDflt.MatchString(code):", "\t\tcase false:")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "a stored column passes the rewrite check" internal/db/lint.go \
  's.replace("\t\tcase storedColumn.MatchString(code):", "\t\tcase false:")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "an index that blocks writes passes the rewrite check" internal/db/lint.go \
  's.replace(" \x26\x26 !concurrently.MatchString(match[1]) {", " \x26\x26 false {")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "a constraint checked at once passes the rewrite check" internal/db/lint.go \
  's.replace("\t\tcase checkedAtOnce.MatchString(code) \x26\x26 !notValid.MatchString(code):", "\t\tcase false:")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "a constraint added NOT VALID is refused" internal/db/lint.go \
  's.replace(" \x26\x26 !notValid.MatchString(code):", ":")' $db -run TestSafeChangesPass
mutate "VACUUM FULL passes the rewrite check" internal/db/lint.go \
  's.replace("\tif vacuumFull.MatchString(code) {", "\tif false {")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "CLUSTER passes the rewrite check" internal/db/lint.go \
  's.replace("} else if cluster.MatchString(code) {", "} else if false {")' $db -run TestStatementsThatRewriteOrLongLockATableAreRefused
mutate "a table made in the same file counts as busy" internal/db/lint.go \
  's.replace("\t\tcreated[tableKey(match[1])] = true", "\t\t_ = match")' $db -run TestSafeChangesPass
mutate "an exception without a reason passes" internal/db/lint.go \
  's.replace("rewrite-ok:[ \\t]*\\S", "rewrite-ok:")' $db -run TestAnExceptionNeedsAReason
mutate "an exception covers the whole file" internal/db/lint.go \
  's.replace("\t\tif rewriteOK.MatchString(statement) {", "\t\tif rewriteOK.MatchString(m.SQL) {")' $db -run TestAnExceptionNeedsAReason
mutate "migrations from before the rule are checked" internal/db/lint.go \
  's.replace("\tif m.Version < LintFrom {", "\tif false {")' $db -run TestEarlierMigrationsAreNotChecked
mutate "contract migrations ignore the grace" internal/app/ops.go \
  's.replace("time.Since(*youngestStart) < grace", "time.Since(*youngestStart) < 10*time.Minute")' $app -run TestContractMigrationsWaitForOlderNodes
mutate "the health check forgets the grace" internal/health/health.go \
  's.replace("> f.ContractGrace+ContractWaitWarnAfter", "> ContractWaitWarnAfter")' $health -run TestAContractMigrationWarnsADayAfterItsGrace
mutate "a negative grace is taken" internal/config/config.go \
  's.replace("\tif d < 0 {\n\t\tl.fail(key", "\tif false {\n\t\tl.fail(key")' ./internal/config/ -run TestContractMigrationsWaitADayByDefault
mutate "the grace is not a day by default" internal/config/config.go \
  's.replace("const defaultContractGrace = 24 * time.Hour", "const defaultContractGrace = 10 * time.Minute")' ./internal/config/ -run TestContractMigrationsWaitADayByDefault
mutate "a worker takes a job of any kind" internal/jobs/jobs.go \
  's.replace("WHERE status = \x27queued\x27 AND kind = ANY($1)", "WHERE status = \x27queued\x27 AND $1::text[] IS NOT NULL")' $app -run TestAJobOfANewerReleaseWaitsForANodeThatKnowsIt
mutate "saving settings drops the fields of a newer release" internal/settings/sections.go \
  's.replace("if _, ok := fresh[name]; !ok \x26\x26 !known[name] {", "if known[name] \x26\x26 false {")' $app -run TestSavingSettingsKeepsFieldsOfANewerRelease
mutate "an embedded section field counts as unknown" internal/settings/sections.go \
  's.replace("\t\tif f.Anonymous \x26\x26 !hasTag {", "\t\tif hasTag \x26\x26 false {")' ./internal/settings/ -run TestTheFieldsASectionKnowsIncludeOmittedAndEmbeddedOnes
mutate "a field left out by omitempty counts as unknown" internal/settings/sections.go \
  's.replace("\t\tname, _, _ := strings.Cut(tag, \",\")", "\t\tname := tag")' ./internal/settings/ -run TestTheFieldsASectionKnowsIncludeOmittedAndEmbeddedOnes

# Spec 054: a node waits instead of looping, the first upgrade without any backup goes on
# once on the record, and migrate asks for the backup too.
mutate "the first upgrade without any backup is refused" internal/app/upgrade.go \
  's.replace("case f.lastBackup.IsZero() \x26\x26 f.firstWithoutBackup:", "case false:")' $app -run TestTheChecksBeforeAnUpgradeSayWhyTheyRefuse
mutate "every upgrade without a backup is waived" internal/app/upgrade.go \
  's.replace("f.firstWithoutBackup = f.lastBackup.IsZero() \x26\x26 !waived", "f.firstWithoutBackup = f.lastBackup.IsZero()")' $app -run TestAnUpgradeWithoutTheBackupTheOperatorAskedForIsRefusedBeforeMigrating
mutate "the first upgrade without a backup leaves no record" internal/app/upgrade.go \
  's.replace("return maxAge > 0 \x26\x26 f.lastBackup.IsZero() \x26\x26 f.firstWithoutBackup", "return false")' $app -run TestTheFirstUpgradeWithoutAnyBackupGoesOnOnceAndIsRecorded
mutate "a refusal is a plain error a node cannot wait on" internal/app/upgrade.go \
  's.replace("len(problems) > 0 {\n\t\treturn \x26UpgradeRefused{Problems: problems}", "len(problems) > 0 {\n\t\treturn errors.New(\"upgrade refused before migrating: no backup was noted\")")' $app -run TestAnUpgradeWithoutTheBackupTheOperatorAskedForIsRefusedBeforeMigrating
mutate "migrate asks for no backup" internal/app/upgrade.go \
  's.replace("if p, refused := backupProblem(facts, time.Now(), maxAge); refused {\n\t\t\treturn", "if p, refused := backupProblem(facts, time.Now(), maxAge); false \x26\x26 refused {\n\t\t\treturn")' $app -run TestMigrateAsksForTheBackupAndGoesOnOnceWhenToldTo
mutate "migrate --without-backup leaves no record" internal/app/upgrade.go \
  's.replace("if err := recordWaiver(ctx, conn, log, \"cli\", waiverOperator); err != nil {", "if err := error(nil); err != nil {")' $app -run TestMigrateAsksForTheBackupAndGoesOnOnceWhenToldTo
mutate "the waiver of an upgrade waits for the sealer" internal/app/upgrade.go \
  's.replace("return audit.RecordSealed(ctx, owner, audit.Event{ActorType: audit.ActorSystem, ActorID: actor,", "return audit.RecordStandalone(ctx, owner, audit.Event{ActorType: audit.ActorSystem, ActorID: actor,")' $app -run TestTheFirstUpgradeWithoutAnyBackupGoesOnOnceAndIsRecorded
mutate "a refusal names a kind twice" internal/app/upgrade.go \
  's.replace("if !slices.Contains(kinds, p.Kind) {", "if !slices.Contains(kinds[:0], p.Kind) {")' $app -run TestARefusalNamesEachKindOnce
mutate "a waiting node is not alive" internal/app/waiting.go \
  's.replace("case r.URL.Path == \"/livez\":", "case false:")' $app -run TestAWaitingNodeIsAliveButNotReady
mutate "a waiting node gives no reasons to a load balancer" internal/app/waiting.go \
  's.replace("case r.URL.Path == \"/readyz\":", "case false:")' $app -run TestAWaitingNodeIsAliveButNotReady
mutate "the API of a waiting node says nothing of when to try again" internal/app/waiting.go \
  's.replace("h.Set(\"Retry-After\", waitingRetryAfter)\n\t\t\twriteWaitingJSON", "writeWaitingJSON")' $app -run TestTheAPIOfAWaitingNodeSaysToTryAgain
mutate "the waiting page shows the reasons in full" internal/app/waiting.go \
  's.replace("_ = waitingPage.Execute(w, waitingFixes(kinds))", "_ = waitingPage.Execute(w, []waitingFix{{Title: refused.Error()}})")' $app -run TestTheWaitingPageNamesTheFixButNoDetails
mutate "a retry keeps the waiting node" internal/app/waiting.go \
  's.replace("\tcase <-retry:\n", "\tcase <-make(chan struct{}):\n")' $app -run TestAWaitingNodeFreesItsAddressWhenItTriesAgain
mutate "SIGHUP does not end the wait" cmd/kenwerk/main.go \
  's.replace("\t\tcase <-hup:\n", "\t\tcase <-make(chan os.Signal):\n")' ./cmd/kenwerk/ -run TestAWaitingNodeTriesAgainOnSIGHUP
mutate "a stopped waiting node reports a failure" cmd/kenwerk/main.go \
  's.replace("if errors.Is(err, context.Canceled) {\n\t\treturn nil", "if false {\n\t\treturn nil")' ./cmd/kenwerk/ -run TestAWaitingNodeStoppedBySIGTERMExitsCleanly
# Spec 112: post-quantum signatures, files in two layers, and outgoing TLS that names its key
# exchange.
mutate "a signature verifies for any purpose" internal/signature/signature.go \
  's.replace("sig, []byte(context))", "sig, nil)").replace("slhdsa.NewMessage(message), []byte(context))", "slhdsa.NewMessage(message), nil)")' ./internal/signature/ -run TestSignaturesOfOnePurposeDoNotVerifyForAnother
mutate "a switch holds without the endorsement of the old key" internal/audit/keychain.go \
  's.replace("\t\tsignature.VerifyEndorsement(roots.Legacy, s.public, s.endorsement) \x26\x26\n", "")' ./internal/audit/ -run TestAMixedChainVerifiesOnlyWithTheRightSwitch
mutate "an Ed25519 anchor holds after the switch" internal/audit/checkpoint.go \
  's.replace("a.publicKey.Algorithm == signature.Ed25519 \x26\x26 a.seq != c.sw.anchorSeq", "false")' ./internal/audit/ -run TestAnEd25519AnchorHoldsOnlyFromBeforeTheSwitch
mutate "an Ed25519 key comes in after the switch" internal/audit/keychain.go \
  's.replace("if sw != nil \x26\x26 k.from >= sw.from {", "if false {")' ./internal/audit/ -run 'TestAKeyWithoutTheInstallationsEndorsementFails|TestAMixedChainVerifiesOnlyWithTheRightSwitch'
mutate "a checkpoint is signed before the switch" internal/audit/checkpoint.go \
  's.replace("\t\tif !switched {\n\t\t\treturn 0, ErrNotSwitched", "\t\tif !switched \x26\x26 false {\n\t\t\treturn 0, ErrNotSwitched")' ./internal/audit/ -run TestNothingIsSignedBeforeTheSwitch
mutate "a head before the switch is signed" internal/audit/checkpoint.go \
  's.replace(" || out.Seq < from)", " || out.Seq < from \x26\x26 false)")' ./internal/audit/ -run TestAHeadBeforeTheSwitchIsNotSigned
mutate "a file of the cascade opens with a wrong commitment" internal/storage/encrypted.go \
  's.replace("subtle.ConstantTimeCompare(commitment, salt[cascadeSaltSize:]) != 1", "subtle.ConstantTimeCompare(commitment, commitment) != 1")' ./internal/storage/ -run TestTamperingWithEitherLayerOfACascadeFails
mutate "the key of a file of the cascade is wrapped in one layer" internal/storage/encrypted.go \
  's.replace("seal, head, saltLen = sealer.SealCascade, cascadeMagic", "seal, head, saltLen = sealer.Seal, cascadeMagic")' ./internal/storage/ -run TestTheKeyOfACascadedFileIsWrappedInBothLayers
mutate "files move into the cascade before the switch" internal/app/cascade.go \
  's.replace("\tif err != nil || !written {\n", "\tif err != nil || !written \x26\x26 false {\n")' ./internal/app/ -run TestTheCascadeTaskMovesEveryFileAndResumes
mutate "the switch does not wait for older nodes" internal/app/ops.go \
  's.replace("ReleaseBeforePostQuantumRuns(ctx, a.pools); err != nil || older {", "ReleaseBeforePostQuantumRuns(ctx, a.pools); err != nil || older \x26\x26 false {")' ./internal/app/ -run TestTheSwitchWaitsForOlderNodes
mutate "outgoing TLS leaves its key exchange to Go" internal/tlsnote/tlsnote.go \
  's.replace("\tout.CurvePreferences = Curves()\n", "")' ./internal/tlsnote/ -run TestTheKeyExchangeOffersMLKEMFirst
mutate "outgoing TLS keeps a floor below 1.2" internal/tlsnote/tlsnote.go \
  's.replace("\tif out.MinVersion < minVersion {\n\t\tout.MinVersion = minVersion\n\t}\n", "")' ./internal/tlsnote/ -run TestHardenRaisesTheFloorToTLS12AndKeepsAHigherOne
mutate "outgoing TLS lowers a floor of 1.3 to 1.2" internal/tlsnote/tlsnote.go \
  's.replace("\tif out.MinVersion < minVersion {\n", "\tif out.MinVersion != 0 {\n")' ./internal/tlsnote/ -run TestHardenRaisesTheFloorToTLS12AndKeepsAHigherOne
mutate "a mail server below TLS 1.3 raises no warning" internal/tlsnote/tlsnote.go \
  's.replace("kind == SMTP \x26\x26 s.BelowTLS13()", "kind == SMTP \x26\x26 false")' ./internal/mail/ -run TestMailOverTLS12IsSentAndWarned
mutate "an old mail server below TLS 1.3 still counts" internal/tlsnote/tlsnote.go \
  's.replace("s.BelowTLS13() \x26\x26 now.Sub(s.ObservedAt) < MailWarnFor", "s.BelowTLS13() \x26\x26 now.Sub(s.ObservedAt) < 2*MailWarnFor")' ./internal/tlsnote/ -run TestOnlyARecentMailServerBelowTLS13Counts
mutate "mail notes nothing of its TLS" internal/mail/smtp.go \
  's.replace("\tif state, ok := c.TLSConnectionState(); ok {\n\t\ts.Notes.Note(tlsnote.SMTP, s.Config.Host, state)\n\t}\n", "")' ./internal/mail/ -run TestMailOverTLS13RaisesNoWarning
mutate "the attention list counts mail over TLS 1.3" internal/console/console.go \
  's.replace("kind = \x27smtp\x27 AND version <> \x27TLS 1.3\x27", "kind = \x27smtp\x27 AND version <> \x27\x27")' ./internal/app/ -run TestTheCryptographyPageShowsWhatIsInUse
mutate "a mail server below TLS 1.3 is only advice" internal/hardening/hardening.go \
  's.replace("sub(\"mail_tls13\", !f.MailBelowTLS13, critical)", "sub(\"mail_tls13\", !f.MailBelowTLS13, advisory)")' ./internal/hardening/ -run TestCryptographyNeedsAttentionOnlyForOldMailTLS
mutate "the security overview does not read the mail servers" internal/app/security_overview.go \
  's.replace("f.MailBelowTLS13 = tlsnote.MailBelowTLS13(notes, f.Now) > 0", "f.MailBelowTLS13 = tlsnote.MailBelowTLS13(notes, f.Now) > 1")' ./internal/app/ -run TestTheCryptographyPageShowsWhatIsInUse
mutate "the page Cryptography is open to every member" internal/httpapi/handlers_installation.go \
  's.replace("\"GET /api/v1/admin/cryptography\", Permission(identity.PermAdministrator)", "\"GET /api/v1/admin/cryptography\", Permission(identity.PermUseProduct)")' ./internal/app/ -run TestTheCryptographyPageIsForAdministratorsAndReachableByAnAssistant
mutate "the page Cryptography is for a session only" internal/httpapi/handlers_installation.go \
  's.replace("\"GET /api/v1/admin/cryptography\", Permission(identity.PermAdministrator)", "\"GET /api/v1/admin/cryptography\", SessionOnly(Permission(identity.PermAdministrator))")' ./internal/app/ -run TestTheCryptographyPageIsForAdministratorsAndReachableByAnAssistant
mutate "a new bundle is checked as Ed25519" internal/exchange/bundlein.go \
  's.replace("\tif m.Version >= postQuantumSince {\n", "\tif m.Version > postQuantumSince {\n")' ./internal/app/ -run TestABundleIsSignedWithSLHDSA
mutate "an Ed25519 bundle does not say it is classical" internal/exchange/bundlein.go \
  's.replace("if b.algorithm == signature.Ed25519 \x26\x26 !slices.Contains(result.Warnings, classicalWarning)", "if false \x26\x26 !slices.Contains(result.Warnings, classicalWarning)")' ./internal/app/ -run TestAnOldEd25519BundleStillImportsAndSaysSo
mutate "a trusted old fingerprint is not followed" internal/exchange/bundlein.go \
  's.replace("(r.EndorsedBy != \"\" \x26\x26 strings.EqualFold(fingerprint, r.EndorsedBy))", "false")' ./internal/app/ -run TestATrustedOldFingerprintIsFollowedThroughTheEndorsement
# Spec 112, D16: every other secret in both layers from the switch on.
mutate "Seal writes one layer after the switch" internal/keys/keys.go \
  's.replace("\tif k.SealsInCascade() {\n\t\treturn k.SealCascade(plaintext, context)", "\tif false {\n\t\treturn k.SealCascade(plaintext, context)")' ./internal/keys/ -run TestSealWritesBothLayersOnlyFromTheSwitchOn
mutate "a secret of one layer counts as sealed as now after the switch" internal/keys/keys.go \
  's.replace("return k.SealedWithCurrent(sealed) \x26\x26 (Cascaded(sealed) || !k.SealsInCascade())", "return k.SealedWithCurrent(sealed)")' ./internal/app/ -run TestResealAfterTheSwitchMovesSecretsOfOneLayer
mutate "a node seals both layers before the switch" internal/app/cascade.go \
  's.replace("\tif err != nil || !switched {\n\t\treturn err\n\t}\n\tk.SealInCascadeFromNowOn()", "\tif err != nil || !switched \x26\x26 false {\n\t\treturn err\n\t}\n\tk.SealInCascadeFromNowOn()")' ./internal/app/ -run TestANodeLearnsTheSwitchMadeElsewhere
mutate "the node that switches seals one layer until its heartbeat" internal/app/ops.go \
  's.replace("\tif err := noteCascadeSwitch(ctx, a.pools, a.keyring); err != nil {\n\t\treturn err\n\t}\n\t// Then seal", "\t// Then seal")' ./internal/app/ -run TestNewSecretsGetBothLayersOnlyFromTheSwitchOn
mutate "the task leaves secrets of one layer" internal/app/cascade.go \
  's.replace("outOfDate: func(sealed []byte) bool { return !keys.Cascaded(sealed) }}", "outOfDate: func(sealed []byte) bool { return false }}")' ./internal/app/ -run TestTheCascadeTaskMovesEverySecretAfterTheSwitch
mutate "the task seals values of another key" internal/app/cascade.go \
  's.replace("outOfDate: func(sealed []byte) bool { return !keys.Cascaded(sealed) }}", "outOfDate: func(sealed []byte) bool { return !a.keyring.SealedAsNow(sealed) }}")' ./internal/app/ -run TestTheTaskLeavesAValueOfAnotherKeyAlone
mutate "the secrets stop moving once the files are done" internal/app/cascade.go \
  's.replace("\tif err := a.moveSecretsToCascade(ctx, budget); err != nil {\n\t\treturn err\n\t}\n\trun, done, err := a.startCascadeRun(ctx)\n\tif err != nil || done {\n\t\treturn err\n\t}\n", "\trun, done, err := a.startCascadeRun(ctx)\n\tif err != nil || done {\n\t\treturn err\n\t}\n\tif err := a.moveSecretsToCascade(ctx, budget); err != nil {\n\t\treturn err\n\t}\n")' ./internal/app/ -run TestASecretWrittenInOneLayerAfterTheMoveIsMovedByTheNextRun
mutate "a reseal after the switch takes the outer layer off" internal/app/keyrotation.go \
  's.replace("\tif err := noteCascadeSwitch(ctx, pool, k); err != nil {\n\t\treturn ResealReport{}, err\n\t}\n", "")' ./internal/app/ -run TestANewKeyAfterTheSwitchKeepsBothLayers
mutate "the page counts no secret as moved" internal/app/cascade.go \
  's.replace("secrets_moved = secrets_moved + $1, secrets_left = $2,", "secrets_moved = 0 * $1, secrets_left = $2,")' ./internal/app/ -run TestTheCascadeTaskMovesEverySecretAfterTheSwitch
# Spec 052, ADR-041: the audit chain is sealed a moment after saving.
audit=./internal/audit/
mutate "a save takes the chain lock again" internal/audit/audit.go \
  's.replace("\t_, err = tx.Exec(ctx, `INSERT INTO audit_pending", "\tif _, err := tx.Exec(ctx, \"SELECT pg_advisory_xact_lock($1)\", chainLockKey); err != nil {\n\t\treturn p.event, err\n\t}\n\t_, err = tx.Exec(ctx, `INSERT INTO audit_pending")' $audit -run TestASaveDoesNotWaitForTheChain
mutate "the sealer does not wait for the chain" internal/audit/seal.go \
  's.replace("tx.Exec(ctx, \"SELECT pg_advisory_xact_lock($1)\", chainLockKey); err != nil {\n\t\treturn 0,", "tx.Exec(ctx, \"SELECT $1::bigint\", chainLockKey); err != nil {\n\t\treturn 0,")' $audit -run TestTheSealerWaitsWhileTheChainIsHeld
mutate "a sealed event stays waiting" internal/audit/seal.go \
  's.replace("batch.Queue(\"DELETE FROM audit_pending WHERE pend = ANY($1)\", sealed)", "_ = sealed")' $audit -run TestVerifyCountsWaitingEvents
mutate "a long backlog stops after one step" internal/audit/seal.go \
  's.replace("if n < SealBatch {", "if n <= SealBatch {")' $audit -run TestABacklogLongerThanOneStepIsSealedWhole
mutate "waiting events are sealed newest first" internal/audit/seal.go \
  's.replace("payload, salt, data FROM audit_pending ORDER BY pend`", "payload, salt, data FROM audit_pending ORDER BY pend DESC`")' $audit -run TestEventsAreSealedInTheOrderTheyBecameVisible
mutate "after a prune of everything the chain starts again" internal/audit/seal.go \
  's.replace("SELECT prev_hash FROM audit_anchors ORDER BY seq DESC LIMIT 1", "SELECT prev_hash FROM audit_anchors WHERE false")' $audit -run TestTheChainGoesOnFromTheAnchorAfterEverythingWasPruned
mutate "a prune leaves events waiting" internal/audit/prune.go \
  's.replace("\t\t_, err = SealIn(ctx, tx, 0)", "\t\t_ = SealIn")' $audit -run TestTheChainGoesOnFromTheAnchorAfterEverythingWasPruned
mutate "erasing leaves the part of a waiting event" internal/audit/audit.go \
  's.replace("OR object_id = $1) AND salt IS NOT NULL`", "OR object_id = $1) AND salt IS NULL`")' $audit -run TestErasingAPersonReachesAWaitingEvent
mutate "a waiting event can be removed" internal/db/migrations/0047_audit_pending.sql \
  's.replace("IF EXISTS (SELECT 1 FROM audit_events WHERE id = OLD.id) THEN", "IF true THEN")' $audit -run TestAWaitingEventCannotBeRemovedOrChanged
mutate "a waiting event can be rewritten" internal/db/migrations/0047_audit_pending.sql \
  's.replace("IF NEW.salt IS NULL AND NEW.data IS NULL", "IF true OR NEW.salt IS NULL AND NEW.data IS NULL")' $audit -run TestAWaitingEventCannotBeRemovedOrChanged
mutate "a list leaves out waiting events" internal/audit/audit.go \
  's.replace("listWaitingSQL, false, f.Limit, keep)", "listWaitingSQL, false, 0, keep)")' $audit -run TestReadersSeeWaitingEventsAtOnce
mutate "an export leaves out waiting events" internal/audit/audit.go \
  's.replace("exportWaitingSQL, false, maxRows-n, write)", "exportWaitingSQL, false, 0, write)")' $audit -run TestReadersSeeWaitingEventsAtOnce
mutate "a check does not count waiting events" internal/audit/audit.go \
  's.replace("\"SELECT count(*) FROM audit_pending\").Scan(&res.Unsealed)", "\"SELECT 0::bigint\").Scan(&res.Unsealed)")' $audit -run TestVerifyCountsWaitingEvents
mutate "events waiting a minute do not warn" internal/health/health.go \
  's.replace("case lag > AuditSealWarnAfter:", "case lag > AuditSealProblemAfter:")' $health -run TestAuditEventsWaitingLongerThanAMinuteWarn
mutate "events waiting fifteen minutes need nobody" internal/health/health.go \
  's.replace("case lag > AuditSealProblemAfter:", "case lag > 2*AuditSealProblemAfter:")' $health -run TestAuditEventsWaitingLongerThanFifteenMinutesAreAProblem
mutate "a worker seals once a minute" internal/app/ops.go \
  's.replace("sealEvery = time.Second", "sealEvery = time.Minute")' $app -run TestAWorkerSealsEverySecond
mutate "a stopping worker leaves events behind" internal/app/ops.go \
  's.replace("if err := a.SealAudit(last); err != nil {", "if err := last.Err(); err != nil {")' $app -run TestAStoppingWorkerSealsWhatIsLeft
mutate "a checkpoint leaves out what waits" internal/app/ops.go \
  's.replace("the sealer already reached.\n\tif err := a.SealAudit(ctx); err != nil {\n\t\treturn err\n\t}", "the sealer already reached.")' $app -run TestTheWitnessLogShowsATailRemovedFromTheDatabase
mutate "a check leaves out what waits" internal/app/ops.go \
  's.replace("func (a *App) CheckAudit(ctx context.Context) (audit.VerifyResult, error) {\n\tif err := a.SealAudit(ctx); err != nil {\n\t\treturn audit.VerifyResult{}, err\n\t}", "func (a *App) CheckAudit(ctx context.Context) (audit.VerifyResult, error) {")' $app -run TestACheckSealsWhatWaitsFirst
mutate "the health page does not see what waits" internal/app/health.go \
  's.replace("(SELECT count(*) FROM audit_pending),\n\t(SELECT min(occurred_at) FROM audit_pending)", "(SELECT 0::bigint),\n\t(SELECT NULL::timestamptz)")' $app -run TestEventsLeftUnsealedShowOnTheHealthPage
mutate "the metrics say nothing waits long" internal/app/gauges.go \
  's.replace("Value: auditLag(f)}", "Value: 0}")' $app -run TestEventsLeftUnsealedShowOnTheHealthPage
mutate "a backup note waits for the sealer" internal/app/upgrade.go \
  's.replace("return audit.RecordSealed(ctx, pool, audit.Event{ActorType: audit.ActorSystem, ActorID: \"cli\",", "return audit.RecordStandalone(ctx, pool, audit.Event{ActorType: audit.ActorSystem, ActorID: \"cli\",")' $app -run TestTheHealthPageShowsTheBackupAndTheDisk

# Spec 056: the configuration file and kenwerk config check.
cfgpkg=./internal/config/
mutate "an unknown key in the file is taken" internal/config/report.go \
  's.replace("\t\tif !l.asked[name] {", "\t\tif false {")' $cfgpkg -run TestAnUnknownKeyInTheFileIsRefusedWithItsLine
mutate "a setting written twice keeps the first" internal/config/file.go \
  's.replace("if earlier, ok := f.entries[name]; ok {", "if earlier, ok := f.entries[name]; ok \x26\x26 false {")' $cfgpkg -run TestASettingWrittenTwiceIsRefused
mutate "a group written twice is merged" internal/config/file.go \
  's.replace("if line, ok := seen[strings.ToUpper(k.Value)]; ok {", "if line, ok := seen[strings.ToUpper(k.Value)]; ok \x26\x26 false {")' $cfgpkg -run TestASettingWrittenTwiceIsRefused
mutate "a list is taken as one value" internal/config/file.go \
  's.replace("\t\tcase yaml.ScalarNode:\n", "\t\tcase yaml.ScalarNode, yaml.SequenceNode:\n")' $cfgpkg -run TestAListWhereOneValueBelongsIsRefused
mutate "the file wins over the environment" internal/config/config.go \
  's.replace("if (ok \x26\x26 v != \"\") || fok {", "if fok {")' $cfgpkg -run TestTheEnvironmentWinsOverTheFile
mutate "an empty variable hides the file" internal/config/config.go \
  's.replace("if (ok \x26\x26 v != \"\") || fok {", "if ok || fok {")' $cfgpkg -run TestAnEmptyVariableLeavesTheFileInEffect
mutate "a key and its _file both in the file are taken" internal/config/config.go \
  's.replace("\tcase has \x26\x26 hasFile:\n", "\tcase false:\n")' $cfgpkg -run TestAKeyAndItsFileVariantBothInTheFileAreRefused
mutate "a secret in a file others read is taken" internal/config/report.go \
  's.replace("if secretKeys[name] \x26\x26 e.text != \"\" \x26\x26 !l.file.private {", "if false {")' $cfgpkg -run TestASecretInAFileOthersCanReadIsRefused
mutate "every file counts as private" internal/config/file.go \
  's.replace("f.private = info.Mode().Perm()\x260o077 == 0", "f.private = info.Mode().Perm()\x260o077 == 0 || true")' $cfgpkg -run TestASecretInAFileOthersCanReadIsRefused
mutate "an error does not name the line of the file" internal/config/config.go \
  's.replace("if o := l.origins[key]; o.source == sourceFile {", "if o := l.origins[key]; false {")' $cfgpkg -run TestYAMLGuessesAreNotTaken
mutate "the report shows secrets" internal/config/report.go \
  's.replace("\tif !secretKeys[key] {\n\t\treturn value", "\tif true {\n\t\treturn value")' $cfgpkg -run TestTheReportNamesEverySourceAndHidesSecrets
mutate "a database address shows its password" internal/config/report.go \
  's.replace("return u.Redacted()", "return u.String()")' $cfgpkg -run TestTheReportNamesEverySourceAndHidesSecrets
mutate "the report hides that the environment overrides the file" internal/config/report.go \
  's.replace("\t\tif o.overruns {", "\t\tif false {")' $cfgpkg -run TestTheReportNamesEverySourceAndHidesSecrets
mutate "the mail server is not tried" internal/config/probe.go \
  's.replace("\tif c.SMTP.Host != \"\" {\n\t\trun(", "\tif false {\n\t\trun(")' $cfgpkg -run TestAMailServerThatDoesNotAnswerWarns
mutate "a discovery document of another issuer passes" internal/config/probe.go \
  's.replace("if strings.TrimSuffix(doc.Issuer, \"/\") != strings.TrimSuffix(issuer, \"/\") {", "if false {")' $cfgpkg -run TestADiscoveryDocumentOfAnotherIssuerWarns
mutate "a failed status of the provider is not named" internal/config/probe.go \
  's.replace("if resp.StatusCode != http.StatusOK {", "if false {")' $cfgpkg -run TestAnIdentityProviderWithoutADiscoveryDocumentWarns
mutate "the publish folder is not tried" internal/config/probe.go \
  's.replace("\tif c.PublishDir != \"\" {\n\t\trun(", "\tif false {\n\t\trun(")' $cfgpkg -run TestAPublishFolderThatCannotBeWrittenWarns
mutate "the test file stays in the publish folder" internal/config/probe.go \
  's.replace("if err := os.Remove(name); err != nil {\n\t\treturn errors.New(\"a test file", "if err := error(nil); err != nil {\n\t\treturn errors.New(\"a test file")' $cfgpkg -run TestTryingThePublishFolderLeavesNothingBehind
mutate "config check passes a configuration a start refuses" cmd/kenwerk/config.go \
  's.replace("\t\treturn errConfigRefused\n", "\t\treturn nil\n")' ./cmd/kenwerk/ -run TestConfigCheckExitsOneOnABadFile

# Spec 058: the console runs backups through a worker, shows the configuration and logs
# people out.
mutate "back up now can wait twice" internal/db/migrations/0048_backup_runs.sql \
  's.replace("CREATE UNIQUE INDEX backup_requests_one_open", "CREATE INDEX backup_requests_one_open")' $app -run TestBackUpNowCanWaitOnceAndIsLimitedPerHour
mutate "back up now has no hourly limit" internal/backups/backups.go \
  's.replace("if lastHour >= RequestsPerHour {", "if false {")' $app -run TestBackUpNowCanWaitOnceAndIsLimitedPerHour
mutate "a taken request is taken again" internal/backups/backups.go \
  's.replace("case err == nil \x26\x26 (claimed == nil || time.Since(*claimed) > staleClaim):", "case err == nil:")' $app -run TestTheWorkerFollowsTheConsole
mutate "the console keep is ignored" internal/backups/backups.go \
  's.replace("\tif b.Keep > 0 {", "\tif false {")' $app -run TestTheWorkerFollowsTheConsole
mutate "the worker waits the whole interval" internal/backups/backups.go \
  's.replace("out.Wait = min(due, pollAtMost)", "out.Wait = due")' $app -run TestTheWorkerFollowsTheConsole
mutate "a report of any name is taken" internal/backups/backups.go \
  's.replace("\tif !backupName.MatchString(r.Name) {\n\t\treturn apperr.Invalid", "\tif false {\n\t\treturn apperr.Invalid")' $app -run TestAWorkerReportIsCheckedAndKeptPlain
mutate "a message keeps its line breaks" internal/backups/backups.go \
  's.replace("\t\tif unicode.IsControl(r) {", "\t\tif unicode.IsControl(r) \x26\x26 false {")' $app -run TestAWorkerReportIsCheckedAndKeptPlain
mutate "a failed backup does not warn" internal/health/health.go \
  's.replace("\tcase f.BackupFailed:", "\tcase false:")' $app -run TestFailedBackupsAndRestoresShowOnTheHealthPage
mutate "a failed test restore does not warn" internal/health/health.go \
  's.replace("\tcase f.RestoreCheckFailed:", "\tcase false:")' $app -run TestFailedBackupsAndRestoresShowOnTheHealthPage
mutate "every failure mails at once" internal/backups/backups.go \
  's.replace("if sentAt == nil || time.Since(*sentAt) >= mailAtMostEvery {", "if true {")' $app -run TestAFailedBackupMailsTheAdministratorsAtMostTwiceADay
mutate "a failure mails people who are not administrators" internal/backups/backups.go \
  's.replace("AND u.anonymised_at IS NULL AND perm_has_global(u.id, \x27administrator\x27)", "AND u.anonymised_at IS NULL")' $app -run TestAFailedBackupMailsTheAdministratorsAtMostTwiceADay
mutate "no address logs everyone out" internal/httpapi/handlers_running.go \
  's.replace("if (strings.TrimSpace(in.Email) == \"\") == !in.All {", "if false {")' $app -run TestAnAdministratorLogsPeopleOutFromTheConsole
# Spec 059: a restore over the live installation from the console.
mutate "a restore takes any name typed" internal/restore/restore.go \
  's.replace("if strings.TrimSpace(a.Confirm) != a.Installation {", "if false {")' $app -run TestOneRestoreAtATimeAndOneADay
mutate "a restore takes a backup that never completed" internal/restore/restore.go \
  's.replace("if !ready.Complete {", "if false {")' $app -run TestOnlyAnAdministratorRestoresACompleteBackup
mutate "a restore runs beside a backup asked for" internal/restore/restore.go \
  's.replace("if ready.BackupOpen {", "if false {")' $app -run TestOneRestoreAtATimeAndOneADay
mutate "two restores a day" internal/restore/restore.go \
  's.replace("if today >= PerDay {", "if today > PerDay {")' $app -run TestOneRestoreAtATimeAndOneADay
mutate "a failed restore lets the nodes serve" internal/restore/restore.go \
  's.replace("StateRestoring, StateChecking, StateFailed))", "StateRestoring, StateChecking, StateChecking))")' $app -run TestARestoreThatFailsHalfwayKeepsTheNodesWaitingUntilTheWayBack
mutate "the nodes wait for a worker that died" internal/restore/restore.go \
  's.replace("(state IN ($1, $2) AND updated_at > now() - make_interval(secs => $3))", "(state IN ($1, $2) AND $3::float8 > 0)")' $app -run TestARestoreThatStoodStillLongBeforeAnyChangeIsNotWaitedFor
mutate "a restore that changed something ends as refused" internal/restore/restore.go \
  's.replace("state = CASE WHEN changed THEN $3 ELSE $4 END,", "state = $4,")' $app -run TestARestoreThatFailsHalfwayKeepsTheNodesWaitingUntilTheWayBack
mutate "restoring is not marked as a change" internal/restore/restore.go \
  's.replace("changed = changed OR $2 = $4", "changed = changed OR $2 = $3")' $app -run TestARestoreThatFailsHalfwayKeepsTheNodesWaitingUntilTheWayBack
mutate "a backup of a newer release is restored" internal/restore/run.go \
  's.replace("if newest > r.NewestKnown {", "if newest > r.NewestKnown+1 {")' $app -run TestABackupOfANewerReleaseIsRefused
mutate "the worker restores under a serving node" internal/restore/run.go \
  's.replace("if err := WaitForNodes(ctx, r.Pool, r.StopWithin, r.Poll); err != nil {", "if err := error(nil); err != nil {")' $app -run TestANodeThatKeepsServingStopsTheRestore
mutate "a password alone confirms a restore" internal/identity/tokens.go \
  's.replace("if method != nil && *method == ConfirmedByPasskey && fresh {", "if true {")' $app -run TestARestoreAsksForASecondFactor
mutate "a wrong code confirms a restore" internal/identity/tokens.go \
  's.replace("\t\t\tif method == \"\" {\n\t\t\t\twrong = true\n", "\t\t\tif false {\n\t\t\t\twrong = true\n")' $app -run TestARestoreAsksForASecondFactor
mutate "a typing error costs the code" internal/httpapi/handlers_running.go \
  's.replace("if strings.TrimSpace(in.Confirm) != installation {", "if false {")' $app -run TestARestoreAsksForTheNameOfTheInstallation
mutate "a node starts to serve during a restore" internal/app/app.go \
  's.replace("if a.restoreBegan(startCtx) {", "if false {")' $app -run '^TestServeRefusesToServeDuringARestore$'
mutate "a serving node ignores a restore" internal/app/restoring.go \
  's.replace("\t\t\tclose(started)\n", "\t\t\t_ = started\n")' $app -run TestAServingNodeStopsWhenARestoreBegins
mutate "a waiting node never serves again" internal/app/restoring.go \
  's.replace("\t\tif now == nil {\n", "\t\tif now == nil {\n\t\t\tcontinue\n\t\t}\n\t\tif false {\n")' $app -run TestANodeWaitsOnThePageWhileARestoreRunsAndGoesOnAfter
mutate "a restore makes the schema ops again" cmd/kenwerk/restore.go \
  's.replace("slices.Contains(fields, \"ops\") || makesPublic", "(false \x26\x26 slices.Contains(fields, \"ops\")) || makesPublic")' ./cmd/kenwerk/ -run TestARestoreLeavesTheSchemaOpsAlone
mutate "the last migration in a dump counts, not the newest" cmd/kenwerk/restore.go \
  's.replace("newest = max(newest, v)", "newest = v")' ./cmd/kenwerk/ -run TestTheNewestMigrationIsReadFromTheDump
mutate "the files step empties any folder" cmd/kenwerk/restore.go \
  's.replace("return \"\", fmt.Errorf(\"restore: %s holds no master.key, so it is not emptied\", data)", "return appUID, nil")' ./cmd/kenwerk/ -run TestTheFilesStepEmptiesOnlyADataFolder
mutate "a backup name may hold a backslash" cmd/kenwerk/restore.go \
  's.replace("strings.ContainsAny(name, `/\\`)", "false")' ./cmd/kenwerk/ -run TestABackupNameStaysInTheBackupFolder

# Spec 061: reads fast on real data, and no read can hold the database for long.
mutate "a query of a request has no limit" internal/db/db.go \
  's.replace("bounded, cancel := context.WithTimeoutCause(ctx, watch.limit, errQueryLimit)", "bounded, cancel := context.WithTimeoutCause(ctx, watch.limit*1000, errQueryLimit)")' ./internal/db/ -run TestAQueryOfARequestStopsAtItsLimit
mutate "a query that ran out is not noticed" internal/db/db.go \
  's.replace("errors.Is(context.Cause(ctx), errQueryLimit)", "false")' ./internal/db/ -run TestAQueryOfARequestStopsAtItsLimit
mutate "a query that failed on its own counts as running out" internal/db/db.go \
  's.replace("data.Err != nil \x26\x26 errors.Is(context.Cause(ctx), errQueryLimit)", "data.Err != nil")' ./internal/db/ -run TestAQueryThatFailsForAnotherReasonDoesNotCountAsRunningOut
mutate "the pool reuses generic plans" internal/db/db.go \
  's.replace("cfg.ConnConfig.RuntimeParams[\"plan_cache_mode\"] = \"force_custom_plan\"", "")' ./internal/db/ -run TestThePoolStillAsksForBothSettings
mutate "the pool compiles plans" internal/db/db.go \
  's.replace("cfg.ConnConfig.RuntimeParams[\"jit\"] = \"off\"", "")' ./internal/db/ -run TestThePoolStillAsksForBothSettings
mutate "for you leaves out watched spaces" internal/feed/feed.go \
  's.replace("WHERE w.user_id = $1 AND w.target_type = \x27space\x27", "WHERE w.user_id = $1 AND w.target_type = \x27none\x27")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "for you leaves out watched branches" internal/feed/feed.go \
  's.replace("WHERE w.user_id = $1 AND w.target_type = \x27branch\x27", "WHERE w.user_id = $1 AND w.target_type = \x27none\x27")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "for you leaves out followed people" internal/feed/feed.go \
  's.replace("WHERE f.user_id = $1\n", "WHERE false\n")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "for you shows an older version" internal/feed/feed.go \
  's.replace("ORDER BY n.number DESC LIMIT 1) v", "ORDER BY n.number LIMIT 1) v")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "the feed shows what one may not see" internal/feed/feed.go \
  's.replace("THEN true END)", "THEN true ELSE true END)")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
mutate "popular counts no comments" internal/feed/feed.go \
  's.replace("SELECT m.page_id, 0, 1 FROM comments m", "SELECT m.page_id, 0, 0 FROM comments m")' $app -run TestTheFeedGivesWhatTheFormerQueryGave
# Spec 060: traces with OpenTelemetry, off by default, never with content.
tracing=./internal/tracing/
mutate "a share of NaN is taken" internal/config/config.go \
  's.replace("if err != nil || !(parsed >= 0 \x26\x26 parsed <= 1) {", "if err != nil || parsed > 1 {")' ./internal/config/ -run TestTracingIsOffByDefaultAndItsShareIsFromZeroToOne
mutate "every new trace is kept by default" internal/config/config.go \
  's.replace("const defaultTracingSample = 0.1", "const defaultTracingSample = 1")' ./internal/config/ -run TestTracingIsOffByDefaultAndItsShareIsFromZeroToOne
mutate "a span runs while tracing is off" internal/tracing/tracing.go \
  's.replace("func Span(ctx context.Context, what, which string) (context.Context, End) {\n\tif !On() {", "func Span(ctx context.Context, what, which string) (context.Context, End) {\n\tif false {")' $tracing -run TestOffDoesNothingAndChangesNothing
mutate "a failed span is not marked" internal/tracing/tracing.go \
  's.replace("span.SetStatus(codes.Error, \"error\")", "span.SetStatus(codes.Unset, \"error\")")' $tracing -run TestSpanRecordsAFailureWithoutItsMessageAndACount
mutate "a count is not recorded" internal/tracing/tracing.go \
  's.replace("trace.SpanFromContext(ctx).SetAttributes(attribute.Int(key, n))", "_ = n")' $tracing -run TestSpanRecordsAFailureWithoutItsMessageAndACount
mutate "a sampled trace that arrives is cut" internal/tracing/tracing.go \
  's.replace("sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(o.Sample))))", "sdktrace.WithSampler(sdktrace.TraceIDRatioBased(o.Sample)))")' $tracing -run TestATraceThatArrivesSampledStaysSampled
mutate "export failures fill the log" internal/tracing/tracing.go \
  's.replace("if now := time.Now(); now.Sub(q.last) >= q.every {", "if now := time.Now(); now.After(q.last) {")' $tracing -run TestExportFailuresAreLoggedAtMostOncePerPeriod
mutate "a request span is not named by its route" internal/tracing/http.go \
  's.replace("\tspan.SetName(pattern)\n", "")' $tracing -run TestARequestSpanIsNamedByItsRouteAndHoldsNoPath
mutate "a request span holds the path" internal/tracing/http.go \
  's.replace("trace.WithAttributes(attribute.String(\"http.request.method\", method)))", "trace.WithAttributes(attribute.String(\"http.request.method\", method), attribute.String(\"url.path\", r.URL.String())))")' $tracing -run TestARequestSpanIsNamedByItsRouteAndHoldsNoPath
mutate "any method names a span" internal/tracing/http.go \
  's.replace("method := methodName(r.Method)", "method := r.Method")' $tracing -run TestARequestWithoutARouteKeepsItsMethod
mutate "a server error does not mark its span" internal/tracing/http.go \
  's.replace("if rec.status >= http.StatusInternalServerError {", "if rec.status > 999 {")' $tracing -run TestAServerErrorMarksTheSpan
mutate "a query span names what follows FROM" internal/tracing/db.go \
  's.replace("if after[strings.ToUpper(w)] \x26\x26 isIdentifier(words[i+1]) {", "if after[strings.ToUpper(w)] {")' $tracing -run TestAStatementIsNamedByOperationAndTableOnly
mutate "a query span names any first word" internal/tracing/db.go \
  's.replace("if !operations[operation] {", "if false {")' $tracing -run TestAStatementIsNamedByOperationAndTableOnly
mutate "a database error is described by its detail" internal/tracing/db.go \
  's.replace("return \"sqlstate \" + pg.Code", "return pg.Detail")' $tracing -run TestAnErrorIsDescribedByItsKindOnly
mutate "a query in a trace not kept makes a span" internal/tracing/db.go \
  's.replace("parent.IsValid() \x26\x26 !parent.IsSampled() {", "false \x26\x26 parent.IsValid() {")' $tracing -run TestAQueryInATraceNotKeptMakesNoSpan
mutate "the end of a query ends the span around it" internal/tracing/db.go \
  's.replace("span, ok := ctx.Value(querySpan{}).(trace.Span)\n\tif !ok {\n\t\treturn\n\t}", "span := trace.SpanFromContext(ctx)")' $tracing -run TestAQueryInATraceNotKeptMakesNoSpan
mutate "an event leaves without its trace" internal/tracing/queue.go \
  's.replace("\tpropagator.Inject(ctx, propagation.HeaderCarrier(http.Header(headers)))\n", "")' $tracing -run TestAnEventCarriesItsTraceThroughTheQueue
mutate "an event is handled outside its trace" internal/tracing/queue.go \
  's.replace("\tctx = propagator.Extract(ctx, propagation.HeaderCarrier(http.Header(headers)))\n", "")' $tracing -run TestAnEventCarriesItsTraceThroughTheQueue
mutate "a log line does not name its span" internal/tracing/log.go \
  's.replace("r.AddAttrs(slog.String(\"trace_id\", sc.TraceID().String()), slog.String(\"span_id\", sc.SpanID().String()))", "_ = sc")' $tracing -run TestALogLineNamesItsSpan
mutate "a logger with attributes loses the span" internal/tracing/log.go \
  's.replace("return logHandler{h.Handler.WithAttrs(attrs)}", "return h.Handler.WithAttrs(attrs)")' $tracing -run TestALogLineNamesItsSpan
mutate "the pool makes no query spans" internal/db/db.go \
  's.replace("\t\tctx = q.trace.TraceQueryStart(ctx, conn, d)\n", "")' $app -run TestTracesOfTheWholeApplicationHoldNoContent
mutate "requests are not traced" internal/httpapi/server.go \
  's.replace("\t\ttraced = append(traced, tracing.Middleware)\n", "\t\t_ = traced\n")' $app -run TestTracesOfTheWholeApplicationHoldNoContent
mutate "the router does not name the span" internal/httpapi/router.go \
  's.replace("\t\ttracing.NameRoute(req.Context(), pattern)\n", "")' $app -run TestTracesOfTheWholeApplicationHoldNoContent
mutate "a listed log event is renamed" internal/queue/queue.go \
  's.replace("\"nats disconnected\"", "\"the queue went away\"")' $app -run TestEveryListedLogEventIsStillWritten
mutate "the sealer is not traced" internal/app/ops.go \
  's.replace("ctx, end := tracing.Span(ctx, \"audit seal\", \"\")", "ctx, end := tracing.Span(ctx, \"audit\", \"\")")' $app -run TestTracesOfTheWholeApplicationHoldNoContent

# Spec 063: the event stream keeps a copy per NATS node, and the database holds the
# settings PgBouncer would drop at connect.
mutate "five copies are refused" internal/config/config.go \
  's.replace("c.NATSReplicas != 3 \x26\x26 c.NATSReplicas != 5:", "c.NATSReplicas != 3:")' ./internal/config/ -run TestAClusterKeepsThreeOrFiveCopies
mutate "the embedded server takes three copies" internal/config/config.go \
  's.replace("case c.NATSReplicas > 1 \x26\x26 c.NATSURL == \"\":", "case false:")' ./internal/config/ -run TestTheEmbeddedServerRefusesMoreThanOneCopy
mutate "the stream ignores the copies it is told to keep" internal/queue/queue.go \
  's.replace("\t\tReplicas:   want,\n", "\t\tReplicas:   1,\n")' ./internal/queue/ -run TestOneServerRefusesThreeCopies
mutate "a node lowers the copies of the stream" internal/queue/queue.go \
  's.replace("return max(existing, configured)", "return configured")' ./internal/queue/ -run TestTheStreamGetsMoreCopiesButNeverFewer
mutate "the database does not hold plan_cache_mode" internal/db/migrations/0050_session_settings.sql \
  's.replace("SET plan_cache_mode = force_custom_plan", "SET application_name = force_custom_plan")' ./internal/db/ -run TestANewSessionPlansWithItsValuesWithoutAskingForIt
mutate "the database does not hold jit" internal/db/migrations/0050_session_settings.sql \
  's.replace("SET jit = off", "SET application_name = off")' ./internal/db/ -run TestANewSessionPlansWithItsValuesWithoutAskingForIt
mutate "a role that does not own the database stops the migration" internal/db/migrations/0050_session_settings.sql \
  's.replace("EXCEPTION WHEN insufficient_privilege THEN", "EXCEPTION WHEN division_by_zero THEN")' ./internal/db/ -run TestTheSessionSettingsAskNothingTheOwnerMayNotDo

# Spec 065: a database restored into a fresh one gets the defaults of 0050 again.
mutate "applying the session settings again does nothing" internal/db/session_settings.go \
  's.replace("_, err := tx.Exec(ctx, SessionSettingsSQL)", "_, err := tx.Exec(ctx, \"SELECT 1\")")' ./internal/db/ -run TestTheSessionSettingsComeBackOnADatabaseThatLostThem
mutate "a node on a restored database leaves the settings lost" internal/app/upgrade.go \
  's.replace("though it is recorded.\n\t\treturn db.ApplySessionSettings(ctx, owner)", "though it is recorded.\n\t\treturn nil")' $app -run TestANodeStartingOnARestoredDatabaseSetsTheSessionSettingsAgain
mutate "migrate leaves the settings lost" cmd/kenwerk/main.go \
  's.replace("if err := db.ApplySessionSettings(ctx, pool); err != nil {", "if err := error(nil); err != nil {")' ./cmd/kenwerk/ -run TestMigrateSetsTheSessionSettingsAgainWithNothingToMigrate
# Spec 064, wave DC1: readers see approved versions only, every change starts review again,
# a publish supersedes the round, a space workflow wins, and no workflow lacks a way out.
mutate "a never-approved page shows to readers" internal/permissions/evaluate.go \
  's.replace("\tif p.ControlHidden {", "\tif false {")' $perms -run TestMatrixEvaluate
mutate "an edit restriction does not stop an author seeing the head" internal/permissions/evaluate.go \
  's.replace("return len(in.Page.EditSubjects) == 0 || in.User.matchesAny(in.Page.EditSubjects)", "return true")' $perms -run TestMatrixEvaluate
mutate "the visible list shows hidden controlled pages" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND p.id NOT IN (SELECT c.page_id FROM perm_control_hidden_pages(u) c)\n", "")' $perms -run TestMatrixSQLAgreesWithEvaluate
mutate "a withdrawn page shows to readers in SQL" internal/db/migrations/0051_document_control.sql \
  's.replace("WHERE pc.approved_version IS NULL OR pc.state_kind = \x27obsolete\x27))", "WHERE pc.approved_version IS NULL))")' $perms -run TestMatrixSQLAgreesWithEvaluate
mutate "a change to approved content reaches readers" internal/pages/pages.go \
  's.replace("\tif controlled \x26\x26 ctl.approved() {\n\t\tworking := p", "\tif false {\n\t\tworking := p")' $app -run TestReadersSeeTheApprovedVersionWhileAChangeWaits
mutate "a change does not start review again" internal/pages/pages.go \
  's.replace("\t\twaits, err := s.restartReview(ctx, tx, c, p, ctl, number, cause)\n", "\t\twaits, err := false, error(nil)\n")' $app -run TestWhatRestartsReview
mutate "an unchanged text still waits for review" internal/pages/control.go \
  's.replace("\t\tif same {\n", "\t\tif same \x26\x26 false {\n")' $app -run TestWhatRestartsReview
mutate "a publish leaves the round open" internal/pages/control.go \
  's.replace("\tif err := endRound(ctx, tx, p.ID, roundStatusSuperseded, cause); err != nil {", "\tif err := error(nil); err != nil {")' $app -run TestAPublishSupersedesTheRoundAndItsAnswers
mutate "an answer about a replaced text counts" internal/pages/control.go \
  's.replace("\t\tif in.Version != ctl.headVersion {", "\t\tif false {")' $app -run TestAPublishSupersedesTheRoundAndItsAnswers
mutate "a reader gets the head" internal/pages/control.go \
  's.replace("\tif !author \x26\x26 !ci.Reviewing {", "\tif false {")' $app -run TestReadersSeeTheApprovedVersionWhileAChangeWaits
mutate "a reader reaches every version of a controlled page" internal/pages/control.go \
  's.replace("return historyView{only: max(currentVersion, 1)}, nil", "return historyView{}, nil")' $app -run TestReadersSeeTheApprovedVersionWhileAChangeWaits
# Wave DC6 (spec 116): what was still open in document control.
mutate "a reader's band shows the head's state" internal/pages/control.go \
  's.replace("\tif st, ok := def.State(ci.approvedStateID); ok {", "\tif st, ok := def.State(ci.approvedStateID); ok \x26\x26 false {")' $app -run TestWhoSeesWhichVersionOnEveryRoute
mutate "a reader learns that a change waits" internal/pages/control.go \
  's.replace("\tci.InReview, ci.DueAt, ci.Overdue, ci.Locked = false, nil, false, false\n", "")' $app -run TestALockedReviewRefusesNewVersionsUntilItEnds
mutate "a locked review takes new versions" internal/pages/control.go \
  's.replace("ok \x26\x26 st.LockEditing {", "ok \x26\x26 st.LockEditing \x26\x26 false {")' $app -run TestALockedReviewRefusesNewVersionsUntilItEnds
mutate "the lock is never checked" internal/pages/pages.go \
  's.replace("\t\tif err := refuseWhileLocked(ctx, tx, ctl); err != nil {", "\t\tif err := error(nil); err != nil {")' $app -run TestALockedReviewRefusesNewVersionsUntilItEnds
mutate "the band hides a lock" internal/pages/control.go \
  's.replace("\t\tci.Locked = st.LockEditing \x26\x26 st.Kind == workflow.KindInReview", "\t\tci.Locked = false \x26\x26 st.Kind == workflow.KindInReview")' $app -run TestALockedReviewRefusesNewVersionsUntilItEnds
mutate "a lock outside a review is saved" internal/workflow/workflow.go \
  's.replace("\t\tif s.LockEditing \x26\x26 s.Kind != KindInReview {", "\t\tif false {")' ./internal/workflow/ -run TestOnlyAReviewStateLocksEditing
mutate "a controlled page asks for approval" internal/pages/approvals.go \
  's.replace("requireUncontrolled(ctx, tx, id, \"controlled\",", "requireUncontrolled(ctx, tx, p.SpaceID, \"controlled\",")' $app -run TestTheOldApprovalRuleStepsAsideForAWorkflow
mutate "a controlled page takes a status" internal/pages/ownership.go \
  's.replace("requireUncontrolled(ctx, tx, p.ID, CodeControlledStatus,", "requireUncontrolled(ctx, tx, p.SpaceID, CodeControlledStatus,")' $app -run TestAStatusMakesWayForTheStateOfAWorkflow
mutate "a moved approval rule still changes" internal/pages/approvals.go \
  's.replace("\t\tif moved {", "\t\tif false {")' $app -run TestTheOldApprovalRuleStepsAsideForAWorkflow
mutate "changing the kinds forgets the moved rule" internal/pages/assign.go \
  's.replace("OR (space_workflows.from_approval_rule AND space_workflows.workflow_id = EXCLUDED.workflow_id)", "OR false")' $app -run TestTheOldApprovalRuleStepsAsideForAWorkflow
mutate "the cleared status leaves no record" internal/pages/assign.go \
  's.replace("\t\tdetails[\"status_cleared\"] = cleared", "\t\t_ = cleared")' $app -run TestAStatusMakesWayForTheStateOfAWorkflow
mutate "a rename changes what a step asks" internal/pages/labels.go \
  's.replace("\t\tif named {", "\t\tif false {")' $app -run TestARenameNeverChangesWhatAStepAsks
mutate "nobody hears of a stand-in" internal/pages/delegation.go \
  's.replace("\t\tif a.via != viaStandIn || a.viaFrom == nil", "\t\tif true || a.via != viaStandIn || a.viaFrom == nil")' $app -run TestAStandInIsToldAsADelegationIs
mutate "a step leaves out its name" internal/pages/control.go \
  's.replace("\"transition\": tr.ID, \"transition_name\": tr.Name, \"from\"", "\"transition\": tr.ID, \"from\"")' $app -run TestEveryStepIsOnRecordWithItsNameAndWho
mutate "an approval after review leaves out its step" internal/pages/review.go \
  's.replace("\"page.approved\", out, map[string]any{\"transition\": tr.ID, \"transition_name\": tr.Name,", "\"page.approved\", out, map[string]any{\"transition\": tr.ID,")' $app -run TestEveryStepIsOnRecordWithItsNameAndWho
mutate "a due date is off the record" internal/pages/deadlines.go \
  's.replace("\"page.review_due_set\"", "\"page.review_due\"")' $app -run TestEveryStepIsOnRecordWithItsNameAndWho
mutate "the export leaves out reading" internal/pages/auditor_export.go \
  's.replace("\tif err := e.writeReading(ctx, id, put); err != nil {", "\tif err := error(nil); err != nil {")' $app -run TestTheAuditorsExportHoldsWhoConfirmedReading
mutate "the feed shows a version waiting for review" internal/feed/feed.go \
  's.replace("WHERE NOT v.silent AND ` + readable(\"v\") + `", "WHERE NOT v.silent")' $app -run TestTheFeedNeverShowsAVersionWaitingForReview
mutate "a space workflow keeps the page workflows" internal/pages/assign.go \
  's.replace("\"DELETE FROM page_workflows pw USING pages p WHERE p.id = pw.page_id AND p.space_id = $1\"", "\"SELECT $1::uuid\"")' $app -run TestTheSpaceWorkflowOverridesPageWorkflows
mutate "a page gets its own workflow under a space workflow" internal/pages/assign.go \
  's.replace("\t\tif spaceWorkflow {", "\t\tif false {")' $app -run TestTheSpaceWorkflowOverridesPageWorkflows
mutate "a branch takes over page workflows unasked" internal/pages/assign.go \
  's.replace("len(replaced) \x3e 0 \x26\x26 !in.ReplaceChildren \x26\x26 !in.Preview", "false")' $app -run TestABranchWorkflowFollowsMovesInAndOut
mutate "a workflow may lack a way to approval" internal/workflow/workflow.go \
  's.replace("\t\tif !leadsToApproval(s.ID, next, states) {", "\t\tif false {")' ./internal/workflow/ -run TestNoAcceptedWorkflowLacksAWayToApproval
mutate "a state may be unreachable" internal/workflow/workflow.go \
  's.replace("\t\tif !reached[s.ID] {", "\t\tif !reached[s.ID] \x26\x26 false {")' ./internal/workflow/ -run TestEachRuleOfAWorkflowIsChecked
mutate "page.workflow is not split off page.edit in SQL" internal/db/migrations/0070_template_rights.sql \
  's.replace(", \x27database.edit\x27, \x27page.workflow\x27]", ", \x27database.edit\x27]")' $perms -run TestTheSplitIsTheSameInGoAndSQL
mutate "the migration gives administrators no workflows" internal/db/migrations/0051_document_control.sql \
  's.replace("SELECT rbac_split_roles_from(\x27space.administer\x27, ARRAY[\x27space.workflows\x27]);", "SELECT 1;")' $perms -run TestBuiltInRolesMatchTheTemplates
mutate "a bundle from before spec 064 gives editors no workflows" internal/exchange/bundlein.go \
  's.replace("permissions.PageWorkflow:      6,", "permissions.PageWorkflow:      1,")' ./internal/exchange/ -run TestABundleOfVersionFiveGivesEditorsAndAdministratorsTheWorkflowPermissions
# Spec 064, wave DC2: reviewers, the rules to pass, independence, and the reading being asked
# gives, which ends with the round.
mutate "a quorum counts as all" internal/workflow/review.go \
  's.replace("\tcase RuleQuorum:\n\t\treturn r.Quorum", "\tcase RuleQuorum:\n\t\treturn asked")' ./internal/workflow/ -run TestPassingCountsByTheRule
mutate "a changes answer does not end the round" internal/workflow/review.go \
  's.replace("\tif changes \x3e 0 {", "\tif false {")' ./internal/workflow/ -run TestPassingCountsByTheRule
mutate "the system ignores a changes answer" internal/pages/review.go \
  's.replace("count(*) FILTER (WHERE answer = \x27changes\x27)", "0")' $app -run TestTheRulesToPassAndOneChangesEndsTheRound
mutate "an author of the change is asked to review it" internal/pages/review.go \
  's.replace("if seen[c.user] || slices.Contains(authors, c.user) {", "if seen[c.user] || len(authors) \x3c 0 {")' $app -run TestIndependence
mutate "an author of the change is added as its reviewer" internal/pages/review.go \
  's.replace("\t\t\tif slices.Contains(authors, user) {", "\t\t\tif len(authors) \x3c 0 {")' $app -run TestAddingAReviewer
mutate "someone not asked answers" internal/pages/review.go \
  's.replace("\t\tif !asked {\n\t\t\treturn apperr.Forbidden()\n\t\t}\n\t\tif in.Version", "\t\tif !asked \x26\x26 false {\n\t\t\treturn apperr.Forbidden()\n\t\t}\n\t\tif in.Version")' $app -run TestOnlyReviewersAnswerAndNobodyStepsAroundTheReview
mutate "someone takes the reviewers' step by hand" internal/pages/control.go \
  's.replace("\t\tif tr.Outcome != \"\" {", "\t\tif false {")' $app -run TestOnlyReviewersAnswerAndNobodyStepsAroundTheReview
mutate "anyone takes a reviewer off" internal/pages/review.go \
  's.replace("\t\tif user != c.UserID {", "\t\tif false {")' $app -run TestRemovalNeedsARightAndAReason
mutate "a reviewer is taken off with too few left" internal/pages/review.go \
  's.replace("\t\timpossible := remaining == 0 || rc.state.Review.Needed(remaining) \x3e remaining\n", "\t\timpossible := false\n")' $app -run TestRemovalNeedsARightAndAReason
mutate "a reader reads the round" internal/pages/review_panel.go \
  's.replace("\tif !author.Allowed \x26\x26 !named {", "\tif !author.Allowed \x26\x26 !named \x26\x26 false {")' $app -run TestTheCompareBaseIsTheApprovedVersionAndReviewCommentsStayWithTheRound
mutate "a reviewer keeps reading after the round" internal/permissions/service.go \
  's.replace("JOIN workflow_rounds r ON r.id = wr.round_id AND r.status = \x27open\x27 AND r.review_stage = wr.stage\n\t\tJOIN page_control pc ON pc.page_id = r.page_id AND pc.state_id = wr.state_id\n\t\tWHERE r.page_id = $2", "JOIN workflow_rounds r ON r.id = wr.round_id AND r.review_stage = wr.stage\n\t\tJOIN page_control pc ON pc.page_id = r.page_id\n\t\tWHERE r.page_id = $2")' $app -run TestARestrictedPageOpensToItsReviewersForTheRoundOnly
mutate "being asked opens more than approval.read" internal/permissions/evaluate.go \
  's.replace("return in.Action == ActionApprovalRead \x26\x26 in.Page.Reviewer", "return in.Page.Reviewer")' $perms -run TestAReviewerReadsTheirPageThroughRestrictionsForTheRoundOnly
mutate "a guest named as a reviewer reads the page" internal/permissions/evaluate.go \
  's.replace("in.Page.Reviewer \x26\x26 in.User.Type == \"member\"", "in.Page.Reviewer")' $perms -run TestAReviewerReadsTheirPageThroughRestrictionsForTheRoundOnly
mutate "a guest is resolved as a reviewer" internal/pages/review.go \
  's.replace("LEFT JOIN users m ON m.id = cand.user_id AND m.type = \x27member\x27", "LEFT JOIN users m ON m.id = cand.user_id")' $app -run TestAddingAReviewer
mutate "a workflow names a guest" internal/pages/workflow_templates.go \
  's.replace("\t\t\t\tif err == nil \x26\x26 typ == \"guest\" {", "\t\t\t\tif false {")' $app -run TestAddingAReviewer
mutate "an author approves around the reviewers" internal/workflow/review.go \
  's.replace("\t\t\tif from.Review != nil \x26\x26 to.Kind == KindApproved {", "\t\t\tif false {")' ./internal/workflow/ -run TestEachRuleOfAReviewIsChecked
# Spec 064, wave DC3: the content around the page. A reader held on the approved version gets
# nothing of a working version through a comment, a file, search, an export, a site, a
# webhook or a notification.
mutate "a reader reads the working version" internal/permissions/service.go \
  's.replace("\treturn reviewsPage(ctx, q, userID, pageID)\n}\n\n// reviewsPage", "\treturn true, nil\n}\n\n// reviewsPage")' $app -run '^(TestReadersDownloadThePinnedVersionOfAFile|TestCommentsOnTheWorkingVersionStayWithItsAuthors)$'
mutate "a comment on the working version reaches readers" internal/comments/comments.go \
  's.replace("\t\tif !editorsOnly {\n\t\t\tif editorsOnly, err = s.aboutWorking(ctx, tx, c, pageID); err != nil {", "\t\tif false {\n\t\t\tif editorsOnly, err = s.aboutWorking(ctx, tx, c, pageID); err != nil {")' $app -run TestCommentsOnTheWorkingVersionStayWithItsAuthors
mutate "a reviewer comments on the working version for readers" internal/comments/comments.go \
  's.replace("\tif !editor.Allowed {\n\t\treturn false, apperr.Conflict", "\tif !editor.Allowed \x26\x26 false {\n\t\treturn false, apperr.Conflict")' $app -run TestAReviewerWhoMayNotEditPutsRemarksInTheReview
mutate "readers get the current version of a file" internal/attachments/pins.go \
  's.replace("\tif err != nil || working {\n\t\treturn nil, err\n\t}\n\treturn p, nil", "\tif err != nil || working || true {\n\t\treturn nil, err\n\t}\n\treturn p, nil")' $app -run '^(TestReadersDownloadThePinnedVersionOfAFile|TestAFileOnlyTheWorkingVersionHoldsStaysWithItsAuthors)$'
mutate "a new version of a shown file starts no review" internal/pages/around.go \
  's.replace("\tif err != nil || !shown {\n\t\treturn err\n\t}", "\tif err != nil || !shown || true {\n\t\treturn err\n\t}")' $app -run TestReadersDownloadThePinnedVersionOfAFile
mutate "a file the approved version shows is taken away" internal/attachments/pins.go \
  's.replace("\t\treturn errPinned()\n", "\t\treturn nil\n")' $app -run TestAFileTheApprovedVersionShowsCannotBeTakenAway
mutate "the Files screen lists a file waiting for review" internal/attachments/versions.go \
  's.replace(" AND a.id NOT IN (SELECT x.attachment_id FROM perm_unpinned_files($1) x)`", "`")' $app -run TestAFileOnlyTheWorkingVersionHoldsStaysWithItsAuthors
mutate "search lets a reader match the working entry" internal/search/words.go \
  's.replace("FROM perm_editable_pages(@user, @credential) e WHERE e.page_id = ANY (ARRAY(\n\tSELECT x.page_id FROM search_working x", "FROM (SELECT y.page_id FROM search_working y WHERE @user::uuid IS NOT NULL) e WHERE e.page_id = ANY (ARRAY(\n\tSELECT x.page_id FROM search_working x")' $app -run TestAWordOnlyInTheWorkingVersionIsNeverFoundByAReader
mutate "SQL: readers find a file by a name waiting for review" internal/db/migrations/0063_content_around_controlled_pages.sql \
  's.replace("SELECT CASE WHEN reader_pinned_at(page) IS NOT NULL THEN", "SELECT CASE WHEN false THEN")' $app -run TestAWordOnlyInTheWorkingVersionIsNeverFoundByAReader
mutate "an export gives a reader the working version" internal/pages/export.go \
  's.replace("\t\tif working \x26\x26 f.head \x3e f.current {", "\t\tif f.head \x3e f.current {")' $app -run TestEveryExportHoldsTheVersionThePersonMaySee
mutate "an export has no control block" internal/exchange/writers.go \
  's.replace("\tif item.page.Control != nil {\n\t\tdoc.Content = append", "\tif false {\n\t\tdoc.Content = append")' $app -run TestEveryExportHoldsTheVersionThePersonMaySee
mutate "an export gives a reader the old versions" internal/exchange/writers.go \
  's.replace("\tif item.page.Control != nil \x26\x26 !item.page.Control.History {", "\tif false {")' $app -run TestEveryExportHoldsTheVersionThePersonMaySee
mutate "an import shows readers the working version" internal/pages/imported.go \
  's.replace("\t\tif v.Number == in.Current {", "\t\tif false {")' $app -run TestABundleKeepsTheRecordAndShowsReadersOnlyWhatWasApproved
mutate "a site gets the working version of a file" internal/sites/build.go \
  's.replace("s.attachments.ListForReaders(ctx, p.ID)", "s.attachments.ListForPage(ctx, p.ID)")' $app -run TestAPublicSiteNeverGetsAWorkingVersion
mutate "a webhook of a reader hears of working changes" internal/webhooks/webhooks.go \
  's.replace("\tif eventType == eventWorkingChanged {", "\tif false {")' $app -run TestWebhooksTellOfWorkingChangesOnlyToThoseWhoMayEdit
mutate "a working change reaches a watcher who may only read" internal/notify/fanout.go \
  's.replace("Event: event, NeedsEdit: true}\n\t\trows, err := s.mentionsThenWatchers(", "Event: event}\n\t\trows, err := s.mentionsThenWatchers(")' $app -run '^(TestWatchersWhoAreReadersHearOnlyOfApprovedVersions|TestAMentionInAWorkingVersionWaitsForTheApproval)$'
mutate "a mail shows a reader a version nobody approved" internal/notify/render.go \
  's.replace("\tif err != nil || (reader \x26\x26 (i.Type != TypeVersionApproved || newest \x3e current)) {", "\tif err != nil || (reader \x26\x26 newest \x3e current \x26\x26 false) {")' $app -run TestEveryNotificationKindForAReaderHoldsNoWorkingText
mutate "a notice for editors stays with someone who lost the right" internal/notify/list.go \
  's.replace("v.page_id IS NOT NULL)\n\t  AND (NOT n.needs_edit OR", "v.page_id IS NOT NULL)\n\t  AND (true OR")' $app -run TestWatchersWhoAreReadersHearOnlyOfApprovedVersions
mutate "a held mention is told twice" internal/notify/fanout.go \
  's.replace("\t\tif !d.Allowed \x26\x26 !slices.Contains(out, person) {", "\t\tif (d.Allowed || !d.Allowed) \x26\x26 !slices.Contains(out, person) {")' $app -run TestAMentionInAWorkingVersionWaitsForTheApproval
mutate "the feed hides an approval" internal/feed/feed.go \
  's.replace("THEN \x27approved\x27 ELSE f.kind END", "THEN f.kind ELSE f.kind END")' $app -run TestTheFeedTellsReadersOfApprovalsAndNeverOfWorkingChanges
mutate "a page from a template ignores its workflow" internal/templates/sets.go \
  's.replace("\tif workflowID == nil || root \x3c 0 ||", "\tif true || workflowID == nil || root \x3c 0 ||")' $app -run TestAPageMadeFromATemplateEntersTheWorkflowItNames
mutate "analytics count the approved version for an author" internal/pages/around.go \
  's.replace("\tworking, err := perms.ReadsWorking(ctx, q, userID, pageID)\n\tif err != nil || !working {", "\tworking, err := perms.ReadsWorking(ctx, q, userID, pageID)\n\tif err != nil || !working || true {")' $app -run TestAnalyticsCountTheVersionThePersonRead
# Spec 064, wave DC4: electronic signatures. The hash covers every part of the content, a
# verification sees every kind of tampering, a confirmation counts once, fresh and for its own
# step, only a person who may sign signs, in a session of their own, and signed records stay.
mutate "the hash leaves out the title" internal/pages/content_hash.go \
  's.replace("\tfield(\"title\", c.Title)\n", "\tfield(\"title\", \"\")\n")' ./internal/pages/ -run TestAnyChangeToTheSignedContentChangesItsHash
mutate "the hash leaves out the document" internal/pages/content_hash.go \
  's.replace("\tfield(\"document\", c.Document)\n", "\tfield(\"document\", \"\")\n")' ./internal/pages/ -run TestAnyChangeToTheSignedContentChangesItsHash
mutate "the hash leaves out the files" internal/pages/content_hash.go \
  's.replace("\tfor _, f := range files {\n", "\tfor _, f := range files[:0] {\n")' ./internal/pages/ -run TestAnyChangeToTheSignedContentChangesItsHash
mutate "the hash leaves out the bytes of a file" internal/pages/content_hash.go \
  's.replace("\t\tfield(\"sha256\", f.SHA256)\n", "")' ./internal/pages/ -run TestAnyChangeToTheSignedContentChangesItsHash
mutate "verification trusts changed content" internal/pages/signatures.go \
  's.replace("\tcase v.Recomputed != v.VersionHash:\n", "\tcase false:\n")' $app -run '^(TestTamperingInTheDatabaseTurnsTheMarkToDoesNotMatch|TestTheAuditorsExportVerifiesOutsideKenwerk)$'
mutate "verification trusts a moved record" internal/pages/signatures.go \
  's.replace("\tcase rec.ContentHash != v.VersionHash:\n", "\tcase false:\n")' $app -run '^(TestTamperingInTheDatabaseTurnsTheMarkToDoesNotMatch)$'
mutate "verification trusts a changed audit entry" internal/pages/signatures.go \
  's.replace("\t\td.Meaning != rec.Meaning {\n", "\t\tfalse {\n")' $app -run '^(TestTamperingInTheDatabaseTurnsTheMarkToDoesNotMatch)$'
mutate "verification trusts a broken chain" internal/pages/signatures.go \
  's.replace("\tif !entry.Linked {\n\t\treturn mismatch(v, reasonChainBroken), nil", "\tif false {\n\t\treturn mismatch(v, reasonChainBroken), nil")' $app -run '^(TestTamperingInTheDatabaseTurnsTheMarkToDoesNotMatch)$'
mutate "a confirmation counts twice" internal/identity/signing.go \
  's.replace("DELETE FROM signing_confirmations WHERE token_hash = $1\n\t\tRETURNING", "UPDATE signing_confirmations SET purpose = purpose WHERE token_hash = $1\n\t\tRETURNING")' $app -run '^(TestAConfirmationThatSignedOnceIsRefusedForTheSameStepAgain)$'
mutate "an expired confirmation signs" internal/identity/signing.go \
  's.replace("\tif !fresh {\n", "\tif false {\n")' $app -run '^(TestAConfirmationCountsOnceForOneSignatureWithinTwoMinutes)$'
mutate "a confirmation signs another step" internal/identity/signing.go \
  's.replace("owner != c.UserID || session != sessionID || bound != purpose || method == nil", "owner != c.UserID || session != sessionID || method == nil")' $app -run '^(TestAConfirmationCountsOnceForOneSignatureWithinTwoMinutes|TestASignatureIsRefusedForAVersionThatChangedAfterItWasConfirmed)$'
mutate "a confirmation of another session signs" internal/identity/signing.go \
  's.replace("owner != c.UserID || session != sessionID || bound != purpose", "owner != c.UserID || bound != purpose")' $app -run '^(TestAConfirmationCountsOnceForOneSignatureWithinTwoMinutes)$'
mutate "a token signs" internal/identity/signing.go \
  's.replace("c.UserID == uuid.Nil || sessionID == uuid.Nil {\n\t\treturn errSigningNeedsPerson()\n\t}\n\tvar live", "c.UserID == uuid.Nil {\n\t\treturn errSigningNeedsPerson()\n\t}\n\tvar live").replace("\tif !live {\n\t\treturn errSigningNeedsPerson()", "\tif false {\n\t\treturn errSigningNeedsPerson()")' $app -run '^(TestASignatureIsRefusedToAnyoneButItsSigner)$'
mutate "someone without the right to sign signs" internal/identity/signing.go \
  's.replace("\tif !enabled {\n", "\tif false {\n")' $app -run '^(TestASignatureIsRefusedToAnyoneButItsSigner|TestAConfirmationCountsOnceForOneSignatureWithinTwoMinutes)$'
mutate "a wrong code is no guess" internal/identity/signing.go \
  's.replace("\t\tif guess {\n", "\t\tif false {\n")' $app -run '^(TestFailedSigningConfirmationsCountTowardTheLockout)$'
mutate "a passkey signs without user verification" internal/identity/signing.go \
  's.replace("options, data, err := s.webauthn.BeginLogin(u, requireLocalCheck())", "options, data, err := s.webauthn.BeginLogin(u)")' $app -run '^(TestAPasskeySignsOnlyWithUserVerification)$'
mutate "an old login at the provider signs" internal/sso/sso.go \
  's.replace("\tif f.FreshAfter != 0 \x26\x26 c.AuthTime < f.FreshAfter {\n", "\tif false {\n")' $app -run '^(TestTheIdentityProviderMustConfirmAfterTheSigningStepBegan|TestAStepUpThroughTheProviderNeedsALoginAfterItStarted)$'
mutate "a step signs without a signature" internal/pages/control.go \
  's.replace("\t\tif tr.SignatureMeaning != \"\" {\n\t\t\tsigned, err := s.sign(", "\t\tif false {\n\t\t\tsigned, err := s.sign(")' $app -run '^(TestASignatureIsRefusedToAnyoneButItsSigner|TestAConfirmationCountsOnceForOneSignatureWithinTwoMinutes)$'
mutate "a signed approval changes" internal/pages/review.go \
  's.replace("\tif signed {\n\t\treturn nil, apperr.Conflict(\"signed_answer_final\"", "\tif false {\n\t\treturn nil, apperr.Conflict(\"signed_answer_final\"")' $app -run '^(TestEveryApprovingReviewerSignsAndARemovedOneCannot)$'
mutate "the trash purges signed records" internal/trash/trash.go \
  's.replace("\t\tkept, err := HoldsSignedRecords(ctx, tx, it)\n", "\t\tkept, err := HoldsSignedRecords(ctx, tx, it)\n\t\tkept = false\n")' $app -run '^(TestSignedVersionsSurviveDeletePurgeAndRemoval)$'
mutate "a signed version is removed" internal/pages/signatures.go \
  's.replace("\tif signed {\n\t\treturn apperr.Conflict(\"signed_version\"", "\tif false {\n\t\treturn apperr.Conflict(\"signed_version\"")' $app -run '^(TestSignedVersionsSurviveDeletePurgeAndRemoval)$'
# Spec 064, wave DC5: time, delegation, read and understood, moves, imports and migration. A
# time-out never approves, the job acts once, nobody gains a place in a round they could not
# hold, a confirmation of reading is bound to its version and its session, a move takes the
# target's rule, an import brings no reader to a working version and no foreign reviewer.
mutate "a time-out approves" internal/pages/review.go \
  's.replace("\tif to.Kind == workflow.KindApproved \x26\x26 outcome != workflow.OutcomeApproved {\n", "\tif false {\n")' $app -run '^(TestATimeOutNeverApproves)$'
mutate "the due job acts on a deadline another worker took" internal/pages/deadlines.go \
  's.replace("\t\tWHERE round_id = $1 AND stage = $2 AND next_at <= now() FOR UPDATE SKIP LOCKED`", "\t\tWHERE round_id = $1 AND stage = $2 FOR UPDATE SKIP LOCKED`")' $app -run '^(TestTheDueJobOnTwoWorkersActsOnceForEachRound)$'
mutate "a reminder does not move its moment on" internal/pages/deadlines.go \
  's.replace("next_at = CASE WHEN $3 THEN due_at ELSE control_working_days_after(now(), 1, $4, $5) END", "next_at = CASE WHEN $3 THEN now() - make_interval(mins => 1) ELSE control_working_days_after(now(), 1, $4, $5) END")' $app -run '^(TestAClockMovedBackGivesOneReminder)$'
mutate "escalation asks an author" internal/pages/deadlines.go \
  's.replace("if slices.Contains(present, c.user) || slices.Contains(authors, c.user) ||", "if slices.Contains(present, c.user) || slices.Contains(authors[:0], c.user) ||")' $app -run '^(TestEscalationAddsTheTargetOnceAndNeverAnAuthor)$'
mutate "a delegate need not be named by the same entry" internal/pages/delegation.go \
  's.replace("\t\tif !named {\n", "\t\tif !named \x26\x26 false {\n")' $app -run '^(TestDelegationNeverWidensWhoMayApprove)$'
mutate "a delegate may be an author" internal/pages/delegation.go \
  's.replace("\t\tif slices.Contains(authors, to) {\n", "\t\tif slices.Contains(authors, to) \x26\x26 false {\n")' $app -run '^(TestDelegationNeverWidensWhoMayApprove)$'
mutate "a delegate of a signed step need not sign" internal/pages/delegation.go \
  's.replace("\tif _, signed := approvalSignature(rc); !signed {\n", "\tif true {\n")' $app -run '^(TestADelegateMustHoldTheRightToSign)$'
mutate "a stand-in the state does not name takes the place" internal/pages/delegation.go \
  's.replace("\t\tif !isNamed || !eligible(*next) {\n", "\t\tif (!isNamed \x26\x26 false) || !eligible(*next) {\n")' $app -run '^(TestAStandInIsAskedOnlyWhenTheyCouldReview)$'
mutate "a chain of stand-ins has no end" internal/pages/delegation.go \
  's.replace("\tfor range maxStandInSteps {\n", "\tfor range maxStandInSteps + 2 {\n")' $app -run '^(TestAStandInIsAskedOnlyWhenTheyCouldReview)$'
mutate "a reader confirms another version" internal/pages/reading.go \
  's.replace("\t\tif approved == nil || *approved != version {\n", "\t\tif approved == nil {\n")' $app -run '^(TestAReadConfirmationIsBoundToTheVersionAndToOpeningIt)$'
mutate "a confirmation needs no opening in its session" internal/pages/reading.go \
  's.replace("\t\tcase opened == nil || *opened != session:\n", "\t\tcase opened == nil:\n")' $app -run '^(TestAReadConfirmationIsBoundToTheVersionAndToOpeningIt)$'
mutate "a late joiner is never asked" internal/pages/deadlines.go \
  's.replace("s.dueDeadlinesPass, s.periodicPass, s.askLateReaders}", "s.dueDeadlinesPass, s.periodicPass}")' $app -run '^(TestPeopleWhoJoinTheGroupLaterAreAsked)$'
mutate "a periodic review makes a new approval" internal/pages/control.go \
  's.replace("\tconfirmation := ctl.approved() \x26\x26 *ctl.approvedVersion == ctl.headVersion\n", "\tconfirmation := false\n")' $app -run '^(TestAPeriodicReviewConfirmsWithoutANewVersion)$'
mutate "page.edit alone touches an exempt label" internal/pages/exempt.go \
  's.replace("\tif !d.Allowed {\n\t\treturn exempt, apperr.Forbidden()\n", "\tif !d.Allowed \x26\x26 false {\n\t\treturn exempt, apperr.Forbidden()\n")' $app -run '^(TestOnlyThoseWhoLookAfterWorkflowsTouchAnExemptLabel|TestAReleaseCopiesLabelsUnderTheRuleForExemptLabels)$'
# Wave RV9: a release copies labels under the rule for exempt labels, a published space follows
# no workflow, reading is asked of those who may read the page, and the job takes only joins.
mutate "a release copies labels past the rule for exempt labels" internal/pages/release.go \
  's.replace("exempt, err := s.requireExemptRights(ctx, tx, c, twin.SpaceID, changedLabels(before, labels))", "exempt, err := s.requireExemptRights(ctx, tx, c, twin.SpaceID, changedLabels(before, before))")' $app -run '^(TestAReleaseCopiesLabelsUnderTheRuleForExemptLabels)$'
mutate "a space that follows a workflow becomes a published space" internal/publishing/pair.go \
  's.replace("\tif err != nil || !follows {\n", "\tif err != nil || !follows || true {\n")' $app -run '^(TestASpaceThatFollowsAWorkflowIsNotLinkedAsThePublishedSpace)$'
mutate "a link skips the check its preview makes" internal/publishing/pair.go \
  's.replace("\t\tif err := checkUncontrolled(ctx, tx, published); err != nil {\n", "\t\tif err := checkUncontrolled(ctx, tx, published); err != nil \x26\x26 false {\n")' $app -run '^(TestASpaceThatFollowsAWorkflowIsNotLinkedAsThePublishedSpace)$'
mutate "someone a restriction keeps out is asked to confirm reading" internal/pages/reading.go \
  's.replace("SELECT $1, $2, r.user_id FROM perm_page_readers($1, ARRAY(", "SELECT $1, $2, r.user_id FROM unnest(ARRAY(").replace("WHERE gm.group_id = ANY($3))) r\n", "WHERE gm.group_id = ANY($3))) r (user_id)\n")' $app -run '^(TestOnlyPeopleWhoMayReadThePageAreAskedToConfirmIt)$'
mutate "a late joiner a restriction keeps out is asked" internal/pages/reading.go \
  's.replace("CROSS JOIN LATERAL perm_page_readers(rq.page_id, ARRAY(", "CROSS JOIN LATERAL unnest(ARRAY(").replace("WHERE j.group_id = ANY (rq.groups))) r\n", "WHERE j.group_id = ANY (rq.groups))) r (user_id)\n")' $app -run '^(TestOnlyPeopleWhoMayReadThePageAreAskedToConfirmIt)$'
mutate "someone who left the group is asked" internal/pages/reading.go \
  's.replace("\t\t\tJOIN group_members gm ON gm.group_id = j.group_id AND gm.user_id = j.user_id\n", "")' $app -run '^(TestTheJobAsksEachLaterJoinerOnceAndOnlyAfterTheyJoin)$'
mutate "a step is taken past its conditions" internal/pages/step_conditions.go \
  's.replace("\tif ok, reason := tr.Allows(f); !ok {\n\t\treturn apperr.Conflict(", "\tif ok, reason := tr.Allows(f); !ok \x26\x26 false {\n\t\treturn apperr.Conflict(")' $app -run '^(TestAStepWithConditionsSaysWhyItCannotBeTaken)$'
mutate "the move keeps the approval of another space" internal/pages/assign.go \
  's.replace("\tcase controlled \x26\x26 cause == settleMovedSpace:\n", "\tcase false:\n")' $app -run '^(TestAMoveToAnotherSpaceTakesItsRule)$'
mutate "a page workflow follows the page to another space" internal/pages/move.go \
  's.replace("\tif _, err := tx.Exec(ctx, \"DELETE FROM page_workflows WHERE page_id = ANY($1)\", tree); err != nil {\n", "\tif _, err := tx.Exec(ctx, \"SELECT $1::uuid[]\", tree); err != nil {\n")' $app -run '^(TestAMoveToAnotherSpaceTakesItsRule)$'
mutate "an import keeps foreign reviewers" internal/pages/bundle_control.go \
  's.replace("\t\tw.Definition = withoutPeople(w.Definition)\n", "")' $app -run '^(TestAnImportNeverBringsReadersToAWorkingVersionNorForeignReviewers)$'
mutate "an import shows readers a working version" internal/pages/bundle_control.go \
  's.replace("\tif pc.ApprovedVersion != nil \x26\x26 current != *pc.ApprovedVersion {\n", "\tif false {\n")' $app -run '^(TestAnImportNeverBringsReadersToAWorkingVersionNorForeignReviewers)$'
mutate "an imported signature verifies whatever the content" internal/pages/imported_signatures.go \
  's.replace("\t\tx.Matches = x.form == ContentForm \x26\x26 bytes.Equal(hash, x.hash)\n", "\t\tx.Matches = x.form == ContentForm || bytes.Equal(hash, x.hash)\n")' $app -run '^(TestImportedSignaturesVerifyAndNeverApprove)$'
mutate "a carried-over approval is not marked" internal/pages/assign.go \
  's.replace("\t\tcarried = todayRound\n", "")' $app -run '^(TestTodaysApprovalsMoveToAWorkflowByChoice)$'
mutate "the move is undone after a round" internal/pages/approval_rule_move.go \
  's.replace("\t\tif acted {\n", "\t\tif false {\n")' $app -run '^(TestTodaysApprovalsMoveToAWorkflowByChoice)$'
mutate "a reason stays out of the audit" internal/pages/control.go \
  's.replace("\t\t\tdetails[\"comment\"] = comment\n", "")' $app -run '^(TestAStepThatNeedsAReasonKeepsItInTheAudit)$'
mutate "pruning removes the records of document control" internal/pages/verify_all.go \
  's.replaceAll("UNION ALL SELECT min(e.occurred_at)", "UNION ALL SELECT NULL::timestamptz")' $app -run '^(TestPruningKeepsTheRecordsOfDocumentControl)$'
# Spec 067: every route that takes an id is walked as a stranger, and the service for
# editing together holds a ticket in place of the cookie.
mutate "anyone reads an export by its id" internal/exchange/export.go \
  's.replace("FROM export_runs WHERE id = $1 AND created_by = $2`", "FROM export_runs WHERE id = $1 AND $2::uuid IS NOT NULL`")' $app -run TestEveryRouteThatTakesAnIDIsProtected
mutate "anyone deletes a saved block by its id" internal/savedblocks/savedblocks.go \
  's.replace("DELETE FROM saved_blocks WHERE id = $1 AND owner_id = $2", "DELETE FROM saved_blocks WHERE id = $1 AND $2::uuid IS NOT NULL")' $app -run TestEveryRouteThatTakesAnIDIsProtected
mutate "the proxy passes the cookie on" internal/httpapi/handlers_collab.go \
  's.replace("\t\tr.Header.Del(\"Cookie\")\n", "")' $app -run TestTheServiceGetsATicketAndNeverTheCookie
mutate "the proxy passes the browser's Authorization on" internal/httpapi/handlers_collab.go \
  's.replace("\t\tr.Header.Del(\"Authorization\")\n", "")' $app -run TestTheServiceGetsATicketAndNeverTheCookie
mutate "the proxy lets in a socket it refused a ticket" internal/httpapi/handlers_collab.go \
  's.replace("ticket, err := s.deps.Collab.Ticket(r.Context(), *p, pageID, formatLevel(r))\n\t\tif err != nil {", "ticket, err := s.deps.Collab.Ticket(r.Context(), *p, pageID, formatLevel(r))\n\t\tif err != nil \x26\x26 false {")' $app -run TestOnlySomeoneWhoMayEditCanConnect
mutate "a token opens the socket" internal/collab/collab.go \
  's.replace("if p.ViaToken || p.SessionID == uuid.Nil || p.NeedsSecondFactor {", "if p.NeedsSecondFactor {")' $app -run TestATokenDoesNotOpenASocket
mutate "a ticket opens another page" internal/collab/collab.go \
  's.replace("(err == nil \x26\x26 t.PageID != pageID)", "(err == nil \x26\x26 false)")' $app -run TestATicketOpensOnlyItsOwnPage
mutate "a ticket outlives its session" internal/collab/collab.go \
  's.replace("p, err := s.identity.PeekSessionByID(ctx, t.SessionID)", "p, err := identity.Principal{User: identity.User{ID: t.UserID}}, error(nil)")' $app -run '^(TestATicketEndsWithItsSession|TestAnOpenEditorDoesNotKeepTheSessionAlive)$'
mutate "a ticket outlives the right to edit" internal/collab/collab.go \
  's.replace("\tperson, err := s.Authorize(ctx, p, pageID)\n\tif err != nil || !person.Allowed {\n\t\treturn Person{}, err\n\t}\n\tt.Expires", "\tperson := Person{Allowed: true, UserID: p.User.ID}\n\tt.Expires")' $app -run TestATicketEndsWhenTheRightToEditEnds
mutate "an open editor keeps the session alive" internal/identity/identity.go \
  's.replace("\tp, _, err := s.sessionWhere(ctx, sessionByID, id)\n", "\tp, _, err := s.sessionWhere(ctx, sessionByID, id)\n\t_, _ = s.pool.Exec(ctx, \"UPDATE sessions SET last_seen_at = now() WHERE id = $1\", id)\n")' $app -run TestAnOpenEditorDoesNotKeepTheSessionAlive
mutate "a ticket's signature is not checked" internal/collab/ticket.go \
  's.replace("if !hmac.Equal(got, want) {", "if len(got) \x3c 0 \x26\x26 !hmac.Equal(got, want) {")' ./internal/collab/ -run '^(TestATicketWithAnotherPersonInItIsRefused|TestATicketFromAnotherKeyIsRefused)$'
mutate "an expired ticket is taken" internal/collab/ticket.go \
  's.replace("if err != nil || !now.Before(t.Expires) {", "if err != nil {")' ./internal/collab/ -run TestATicketPastItsExpiryIsRefused
mutate_collab "the service asks without a ticket" access.mjs \
  's.replace("if (!ticket) return null;", "")' access.test.mjs
mutate_collab "the service takes a yes without a new ticket" access.mjs \
  's.replace("return answer.allowed \x26\x26 answer.ticket ? answer : null;", "return answer.allowed ? answer : null;")' access.test.mjs
mutate_collab "a recheck keeps the old ticket" access.mjs \
  's.replace("entry.ticket = answer.ticket;", "")' access.test.mjs
mutate_collab "a refused recheck leaves the connection open" access.mjs \
  's.replace("entry.close(CLOSE_ACCESS_ENDED);", "")' access.test.mjs
mutate_collab "a failed API at the recheck keeps the connection" access.mjs \
  's.replace(".catch(() =\x3e null)", ".catch(() =\x3e ({ ticket: entry.ticket }))")' access.test.mjs
mutate_collab "the service reads the cookie" access.mjs \
  's.replace("return requestHeaders.get(TICKET_HEADER) ?? \x27\x27;", "return requestHeaders.get(TICKET_HEADER) ?? requestHeaders.get(\x27cookie\x27) ?? \x27\x27;")' access.test.mjs

# Spec 066, wave RV1: an editing socket holds no place of reading and has caps of its own,
# only a system administrator acts on one, an administrator sends a reset link, a provider
# that does not answer holds no login, a restore is for system administrators, a wrong code
# is counted and audited, and an untrusted proxy shows in System health.
httpapi=./internal/httpapi/
mutate "an editing socket waits in the order of reading" internal/httpapi/admission.go \
  's.replace("\"/metrics\", collabSocketPath}", "\"/metrics\"}")' $httpapi -run TestOpenEditorSocketsLeaveReadingFree
mutate "an editing socket is timed as a request" internal/httpapi/middleware.go \
  's.replace("if r.URL.Path == collabSocketPath {", "if false {")' $httpapi -run TestEditorSocketsAreNotTimedAsRequests
mutate "one login takes every socket of a node" internal/httpapi/collab_sockets.go \
  's.replace(" || c.perKey[key] >= c.maxPerKey", "")' $httpapi -run TestOnePersonCannotTakeEverySocketOfANode
mutate "a node takes sockets without end" internal/httpapi/collab_sockets.go \
  's.replace("c.total >= c.maxTotal || ", "")' $httpapi -run TestOnePersonCannotTakeEverySocketOfANode
mutate "an administrator acts on a system administrator" internal/identity/users.go \
  's.replace("\treturn s.callerIsSystemAdministrator(ctx, q, c)\n}\n\n// mayActOnGroup", "\treturn nil\n}\n\n// mayActOnGroup")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator changes a group that holds system administration" internal/identity/users.go \
  's.replace("\treturn s.callerIsSystemAdministrator(ctx, q, c)\n}\n\nfunc (s *Service) callerIsSystemAdministrator", "\treturn nil\n}\n\nfunc (s *Service) callerIsSystemAdministrator")' $app -run TestOnlyASystemAdministratorChangesASystemAdministrationGroup
mutate "an administrator renames a system administrator" internal/identity/users.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET display_name", "\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET display_name")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator disables a system administrator" internal/identity/users.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET status", "\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET status")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator lifts the password stop of a system administrator" internal/identity/users.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\ttag, err := tx.Exec(ctx, `UPDATE local_credentials", "\t\ttag, err := tx.Exec(ctx, `UPDATE local_credentials")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator resets the second factor of a system administrator" internal/identity/factors.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif err := s.removeTOTP(", "\t\tif err := s.removeTOTP(")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator sets the end date of a system administrator" internal/identity/lifecycle.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET expires_at", "\t\ttag, err := tx.Exec(ctx, \"UPDATE users SET expires_at")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator anonymises a system administrator" internal/identity/lifecycle.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tcode := strings.ReplaceAll", "\t\tcode := strings.ReplaceAll")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an administrator sends a reset link to a system administrator" internal/identity/lifecycle.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif _, err := tx.Exec(ctx, \"DELETE FROM auth_challenges", "\t\tif _, err := tx.Exec(ctx, \"DELETE FROM auth_challenges")' $app -run TestOnlyASystemAdministratorActsOnASystemAdministrator
mutate "an owner or administrator adds to a group that holds system administration" internal/identity/groups.go \
  's.replace("userID uuid.UUID) error {\n\tif err := s.mayActOnGroup(ctx, tx, c, groupID); err != nil {\n\t\treturn err\n\t}\n\tif _, err := s.GetUser(", "userID uuid.UUID) error {\n\tif _, err := s.GetUser(")' $app -run TestOnlyASystemAdministratorChangesASystemAdministrationGroup
mutate "an administrator takes a system administrator out of a group" internal/identity/groups.go \
  's.replace("\tif err := s.mayActOn(ctx, tx, c, userID); err != nil {\n\t\treturn err\n\t}\n", "")' $app -run TestOnlyASystemAdministratorChangesASystemAdministrationGroup
mutate "an administrator deletes a group that holds system administration" internal/identity/groups.go \
  's.replace("\t\tif err := s.mayActOnGroup(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run TestOnlyASystemAdministratorChangesASystemAdministrationGroup
mutate "an account from a provider gets a reset link" internal/identity/lifecycle.go \
  's.replace("u.Source != SourceLocal || u.Type == TypeService", "u.Type == TypeService")' $app -run TestAResetLinkIsOnlyForLocalAccounts
mutate "without mail the reset link is lost" internal/identity/lifecycle.go \
  's.replace("\t\t\tout.Link = link\n", "")' $app -run TestAnAdministratorSendsAResetLinkAndNeverChoosesThePassword
mutate "with mail the reset link shows too" internal/identity/lifecycle.go \
  's.replace("\t\t} else {\n\t\t\tout.Link = link\n\t\t}", "\t\t}\n\t\tout.Link = link")' $app -run TestAPersonIsToldOfEveryChangeToTheirSignIn
mutate "a reset link from an administrator leaves no trace" internal/identity/lifecycle.go \
  's.replace("\"auth.reset_link_sent\"", "\"auth.reset_link_made\"")' $app -run TestAnAdministratorSendsAResetLinkAndNeverChoosesThePassword
mutate "a silent provider holds a login for ever" internal/sso/sso.go \
  's.replace("client = \x26http.Client{Timeout: p.discoveryTimeout}", "client = \x26http.Client{}")' ./internal/sso/ -run TestAProviderThatNeverAnswersDoesNotHoldLoginsForEver
mutate "every login asks the provider again at once" internal/sso/sso.go \
  's.replace("\t\tcase p.inFlight != nil:", "\t\tcase false:")' ./internal/sso/ -run TestOneSlowDiscoveryDoesNotQueueEveryLoginBehindIt
mutate "a failed discovery is not remembered" internal/sso/sso.go \
  's.replace("case p.failure != nil \x26\x26 p.now().Sub(p.failedAt) < failurePause:", "case false:")' ./internal/sso/ -run TestAFailedDiscoveryIsRememberedForAWhile
mutate "an administrator restores a backup" internal/httpapi/handlers_running.go \
  's.replace("system := SessionOnly(Permission(identity.PermSystemAdministrator))", "system := admin")' $app -run TestOnlyASystemAdministratorRestores
mutate "codes for a restore are tried without end" internal/httpapi/handlers_installation.go \
  's.replace("if code != \"\" \x26\x26 !s.loginByAcc.allow(\"2fa:\"", "if false \x26\x26 !s.loginByAcc.allow(\"2fa:\"")' $app -run TestWrongCodesForARestoreAreAuditedAndLimited
mutate "a wrong code leaves no trace" internal/identity/tokens.go \
  's.replace("\t\tif wrong {", "\t\tif wrong \x26\x26 false {")' $app -run TestWrongCodesForARestoreAreAuditedAndLimited
mutate "logins from one address do not warn" internal/health/health.go \
  's.replace("if f.OneLoginAddress != \"\" {", "if false {")' ./internal/health/ -run TestLoginsThatAllComeFromOnePrivateAddressWarn
mutate "a shared public address warns of a proxy" internal/app/health.go \
  's.replace("(!a.IsPrivate() \x26\x26 !a.IsLoopback())", "!a.IsValid()")' $app -run TestLoginsThatAllComeFromOnePrivateAddressAreSeen
mutate "one person alone warns of a proxy" internal/app/health.go \
  's.replace(" AND count(DISTINCT user_id) > 1", "")' $app -run TestLoginsThatAllComeFromOnePrivateAddressAreSeen
# Spec 069: experimental parts start off, a passkey after the password, scopes by route.
mutate "every experimental part counts as on" internal/features/experimental.go \
  's.replace("return slices.Contains(v.On, part), nil", "return len(v.On) >= 0, nil")' $app -run TestANewInstallationRefusesEveryExperimentalPart
mutate "an off part is served" internal/features/experimental.go \
  's.replace("\tif !on {\n\t\treturn experimentalOff()", "\tif !on \x26\x26 false {\n\t\treturn experimentalOff()")' $app -run TestANewInstallationRefusesEveryExperimentalPart
mutate "an unknown experimental part is stored" internal/features/experimental.go \
  's.replace("if !slices.Contains(ExperimentalParts, part) {", "if false {")' $app -run TestOnlyAnExperimentalPartCanBeTurnedOn
mutate "a part named twice is stored twice" internal/features/experimental.go \
  's.replace("if !slices.Contains(on, part) {", "if true {")' $app -run TestAnAdministratorTurnsOnOneExperimentalPart
mutate "a rule runs while automation is off" internal/automation/match.go \
  's.replace("if err != nil || !on {\n\t\treturn false, err\n\t}\n\tif rc.SpaceID == nil {", "if err != nil || (!on \x26\x26 false) {\n\t\treturn false, err\n\t}\n\tif rc.SpaceID == nil {")' $app -run TestARuleStopsRunningWhenAutomationIsTurnedOff
mutate "the rule routes are served while automation is off" internal/httpapi/handlers_rules.go \
  's.replace("return s.experimental(features.ExperimentalAutomation, next)\n", "_ = features.ExperimentalAutomation\n\t\treturn next\n")' $app -run TestANewInstallationRefusesEveryExperimentalPart
mutate "a bundle is made while bundles are off" internal/httpapi/handlers_exchange.go \
  's.replace("s.experimental(features.ExperimentalBundles, s.handleBundleStart)", "s.handleBundleStart")' $app -run TestANewInstallationRefusesEveryExperimentalPart
mutate "a restore is asked for while it is off" internal/httpapi/handlers_running.go \
  's.replace("s.experimental(features.ExperimentalConsoleRestore, s.handleRestoreRequest)", "func() http.HandlerFunc { _ = features.ExperimentalConsoleRestore; return s.handleRestoreRequest }()")' $app -run TestANewInstallationRefusesEveryExperimentalPart
mutate "a database is made while databases are off" internal/pages/pages.go \
  's.replace("if in.Kind == KindDatabase {\n\t\t\tif err := s.features.RequireExperimental", "if false {\n\t\t\tif err := s.features.RequireExperimental")' $app -run 'TestANewInstallationRefusesEveryExperimentalPart|TestADatabaseOutlivesTheSwitch'
mutate "the screens are offered databases while they are off" internal/httpapi/handlers.go \
  's.replace("slices.Contains(experimental.On, features.ExperimentalDatabases)", "true")' $app -run TestANewInstallationStartsWithEveryExperimentalPartOff
mutate "the example makes a database while databases are off" internal/example/example.go \
  's.replace("if !databases {", "if !databases \x26\x26 false {")' $app -run TestTheExampleLeavesItsDatabaseOutWhileDatabasesAreOff
mutate "the example leaves its database out while databases are on" internal/example/example.go \
  's.replace("if !databases {", "if !databases || true {")' $app -run TestTheExampleShowsItsDatabaseWhileDatabasesAreOn
mutate "an upgrade turns on a part that left no trace" internal/db/migrations/0054_experimental_parts.sql \
  's.replace("(\x27automation\x27, EXISTS (SELECT 1 FROM automation_rules))", "(\x27automation\x27, true)")' $app -run 'TestANewInstallationStartsWithEveryExperimentalPartOff|TestAnUpgradeTurnsOnOnlyWhatWasUsed'
mutate "an upgrade forgets a database" internal/db/migrations/0054_experimental_parts.sql \
  's.replace("EXISTS (SELECT 1 FROM pages WHERE kind = \x27database\x27)", "false")' $app -run TestAnUpgradeKeepsEveryExperimentalPartInUse
mutate "an upgrade overrides a choice already made" internal/db/migrations/0054_experimental_parts.sql \
  's.replace("ON CONFLICT (key) DO NOTHING", "ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value")' $app -run TestAnUpgradeKeepsAChoiceAlreadyMade
mutate "a password alone opens an account with a passkey" internal/identity/factors.go \
  's.replace("if passkey {\n\t\tmethods = append(methods, SecondFactorPasskey)", "if false {\n\t\tmethods = append(methods, SecondFactorPasskey)")' $app -run TestAPasswordLoginAsksForThePasskeyOfAnAccountThatHasOnlyThat
mutate "a code is not offered beside a passkey" internal/identity/factors.go \
  's.replace("if code {\n\t\tmethods = append(methods, SecondFactorCode)", "if false {\n\t\tmethods = append(methods, SecondFactorCode)")' $app -run TestALoginOffersTheSecondFactorsTheAccountHas
mutate "a space export needs only the read scope" internal/httpapi/scopes.go \
  's.replace("\"GET /api/v1/spaces/{id}/export.zip\":", "\"GET /api/v1/spaces/{id}/export.zip\": \"space:read\", \"x\":")' $app -run 'TestEveryExportRouteNeedsMoreThanTheReadScope|TestTheWriteScopeNoLongerCoversWhatReachesOutside|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow'
# Spec 085: every change of Administration needs a signed-in session; a token only reads it.
mutate "a token changes Administration" internal/httpapi/router.go \
  's.replace("\ta = withAdministrationRule(pattern, a)\n", "")' $app -run '^TestEveryAdministrationChangeNeedsASession$'
mutate "only a PUT of Administration needs a session" internal/httpapi/router.go \
  's.replace("|| method == http.MethodGet || method == http.MethodHead {", "|| method != http.MethodPut {")' $app -run '^TestEveryAdministrationChangeNeedsASession$'
mutate "a token cannot read Administration" internal/httpapi/router.go \
  's.replace("|| method == http.MethodGet || method == http.MethodHead {", "|| method == http.MethodOptions {")' $app -run '^TestEveryAdministrationChangeNeedsASession$'
mutate "a route of Administration without a method takes a token" internal/httpapi/router.go \
  's.replace("\t\tmethod, path = \"\", pattern\n", "\t\treturn a\n")' ./internal/httpapi/ -run '^TestAnAdministrationChangeIsSessionOnlyWhateverRuleItWasGiven$'
# Spec 096, wave MC2: a credential never does more than its scopes, its spaces and its person.
mutate "the scope check of a token is skipped" internal/httpapi/credentials.go \
  's.replace("if a.scope != identity.ScopeAny && !p.Holds(a.scope) {", "if false {")' $app -run 'TestTokens|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow|TestANewWriteTokenNeitherSharesNorChangesAccess'
mutate "every route needs only content:read" internal/httpapi/router.go \
  's.replace("\ta.scope = scope\n", "\ta.scope = identity.ScopeContentRead\n")' $app -run 'TestATokenReachesOnlyWhatItsScopesAndSpacesAllow|TestTheWriteScopeNoLongerCoversWhatReachesOutside'
mutate "a route without a scope starts" internal/httpapi/router.go \
  's.replace("\tif !ok {\n\t\tpanic(", "\tif !ok && false {\n\t\tpanic(")' ./internal/httpapi/ -run '^TestARouteWithoutAScopeDoesNotStart$'
mutate "scope:none on a route a token reaches starts" internal/httpapi/router.go \
  's.replace("if scope == identity.ScopeNone && !a.sessionOnly {", "if scope == identity.ScopeNone && !a.sessionOnly && false {")' ./internal/httpapi/ -run '^TestScopeNoneIsOnlyForRoutesNoTokenReaches$'
mutate "sharing needs only content:write" internal/httpapi/scopes.go \
  's.replace("\"POST /api/v1/pages/{id}/share\":", "\"POST /api/v1/pages/{id}/share\": \"page:write\", \"y\":")' $app -run 'TestTheWriteScopeNoLongerCoversWhatReachesOutside|TestANewWriteTokenNeitherSharesNorChangesAccess'
mutate "a new write token shares" internal/identity/scopes.go \
  's.replace("ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeAccountWrite},", "ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeContentShare, ScopeSpacesManage, ScopeAccountWrite},")' $app -run '^TestANewWriteTokenNeitherSharesNorChangesAccess$'
mutate "an old write token loses sharing" internal/identity/scopes.go \
  's.replace("ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeContentShare, ScopeSpacesManage, ScopeAccountWrite},", "ScopeWrite:  {ScopeContentWrite, ScopeContentDelete, ScopeAccountWrite},")' $app -run 'TestATokenReachesOnlyWhatItsScopesAndSpacesAllow|TestAnOldWriteTokenKeepsItsRightsAndSaysSo'
mutate "an old write token shares without a note" internal/httpapi/credentials.go \
  's.replace("\tp.UsesOldWrite = p.HeldThroughOldWrite(a.scope)\n", "")' $app -run '^TestAnOldWriteTokenKeepsItsRightsAndSaysSo$'
mutate "the space limit is dropped from Evaluate" internal/permissions/evaluate.go \
  's.replace("insideCredentialLimit(in.User, in.Space.ID)", "true")' $perms -run 'TestMatrixEvaluate|TestMatrixSQLAgreesWithEvaluate|TestAUserOutsideTheLimitIsNotFound'
mutate "SQL: the allowed spaces are ignored" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND (allowed IS NULL OR g.space_id = ANY (allowed))\n", "")' $perms -run 'TestMatrixSQLAgreesWithEvaluate|TestTheSmallerListsKeepToTheLimit'
mutate "the limit of a credential is not loaded" internal/permissions/credential.go \
  's.replace("\t\tu.Spaces = limit.spaces\n", "")' $perms -run '^TestTheLimitOfACredentialIsItsOwnPersonsAlone$'
mutate "the limit of a credential binds someone else" internal/permissions/credential.go \
  's.replace("if ok && limit.userID == u.ID {", "if ok {")' $perms -run '^TestTheLimitOfACredentialIsItsOwnPersonsAlone$'
mutate "a request forgets the limit of its token" internal/httpapi/middleware.go \
  's.replace("ctx := permissions.WithCredentialSpaces(r.Context(), p.User.ID, p.Spaces)", "ctx := permissions.WithCredentialSpaces(r.Context(), p.User.ID, nil)")' $app -run '^TestALimitedTokenFindsNothingOutsideItsSpaces$'
mutate "the list of spaces ignores the limit" internal/spaces/spaces.go \
  's.replace("ORDER BY lower(name), id`, c.UserID, permissions.CredentialSpaces(ctx))", "ORDER BY lower(name), id`, c.UserID, []uuid.UUID(nil))")' $app -run '^TestALimitedTokenFindsNothingOutsideItsSpaces$'
mutate "search ignores the limit" internal/search/words.go \
  's.replace("\targs[\"credential\"] = permissions.CredentialSpaces(ctx)\n", "\targs[\"credential\"] = permissions.CredentialSpaces(context.Background())\n")' $app -run '^TestALimitedTokenFindsNothingOutsideItsSpaces$'
mutate "a limited token makes a space" internal/httpapi/credentials.go \
  's.replace("(spaceBoundless[r.Pattern] || identity.IsAdminScope(a.scope))", "identity.IsAdminScope(a.scope)")' $app -run 'TestALimitedTokenFindsNothingOutsideItsSpaces|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow'
mutate "a limited token reaches Administration" internal/identity/tokens.go \
  's.replace("if len(in.Spaces) > 0 && slices.ContainsFunc(out, IsAdminScope) {", "if false {")' $app -run '^TestATokenIsLimitedOnlyToSpacesItsPersonSeesAndNeverToAdministration$'
mutate "a token is limited to a space its person cannot see" internal/identity/tokens.go \
  's.replace("\tif seen != len(spaces) {", "\tif seen < 0 {")' $app -run '^TestATokenIsLimitedOnlyToSpacesItsPersonSeesAndNeverToAdministration$'
mutate "a token is limited to 51 spaces" internal/identity/tokens.go \
  's.replace("if len(spaces) > MaxTokenSpaces {", "if len(spaces) > 2*MaxTokenSpaces {")' $app -run '^TestATokenIsLimitedOnlyToSpacesItsPersonSeesAndNeverToAdministration$'
mutate "an event of a token names no token" internal/identity/caller.go \
  's.replace(", Via: c.Meta.Via}", "}")' $app -run '^TestEveryEventOfATokenNamesTheToken$'
mutate "a request through a token carries no via" internal/httpapi/middleware.go \
  's.replace("\t\tmeta.Via = p.Via()\n", "")' $app -run 'TestEveryEventOfATokenNamesTheToken|TestAnOldWriteTokenKeepsItsRightsAndSaysSo'
mutate "the per-person limit is skipped" internal/httpapi/credentials.go \
  's.replace("case !s.credentialLimits.person.allow(p.User.ID.String()):", "case false:")' ./internal/httpapi/ -run '^TestEveryTokenOfAPersonCountsTowardsOneLimit$'
mutate "an assistant changes without a limit" internal/httpapi/credentials.go \
  's.replace("case !s.credentialLimits.changes.allow(token):", "case false:")' ./internal/httpapi/ -run '^TestAnAssistantChangesAtMost120TimesAMinute$'
mutate "an assistant deletes and shares without a limit" internal/httpapi/credentials.go \
  's.replace("case identity.ScopeIs(a.scope, identity.ClassRisky) && !s.credentialLimits.risky.allow(token):", "case false:")' ./internal/httpapi/ -run '^TestAnAssistantDeletesOrSharesAtMost20TimesAMinute$'
mutate "a limited token is not told when to try again" internal/httpapi/credentials.go \
  's.replace("\tw.Header().Set(\"Retry-After\", strconv.Itoa(rateLimitedRetrySeconds))\n", "\t_ = strconv.Itoa(rateLimitedRetrySeconds)\n")' $app -run '^TestATokenPastItsLimitIsToldWhenToTryAgain$'
# Spec 096, wave MC3: the tools for assistants do no more than the API lets their token do.
mcp=./internal/mcp/
mutate "scope:any is allowed on any route" internal/httpapi/router.go \
  's.replace("if scope == identity.ScopeAny && !slices.Contains(selfRoutes, pattern) {", "if scope == identity.ScopeAny && !slices.Contains(selfRoutes, pattern) && false {")' ./internal/httpapi/ -run '^TestScopeAnyIsOnlyForWhatACredentialLearnsAboutItself$'
mutate "a route of scope:any refuses tokens" internal/httpapi/credentials.go \
  's.replace("if a.scope != identity.ScopeAny && !p.Holds(a.scope) {", "if !p.Holds(a.scope) {")' $app -run '^TestMyCredentialTellsATokenWhatItHoldsAndNoMore$'
mutate "call_api sends a route of the never list" internal/mcp/reach.go \
  's.replace("if found, ok := h.(reachHandler); ok && pattern != \"\" {", "if found, ok := h.(reachHandler); ok && pattern == \"x\" {")' $mcp -run '^(TestCallAPINeverSendsWhatAnAssistantMayNotDo|TestEachRouteHasTheReachOfItsList)$'

mutate "call_api sends what it should refuse" internal/mcp/catalogue_api.go \
  's.replace("if reach := Classify(method, p); reach.Class != ClassCallAPI {", "if reach := Classify(method, p); false \x26\x26 reach.Class != ClassCallAPI {")' $mcp -run '^TestCallAPINeverSendsWhatAnAssistantMayNotDo$'
mutate "call_api sends a path that is not clean" internal/mcp/catalogue_api.go \
  's.replace("path.Clean(p) != p ||", "path.Clean(p) == \"\" \x26\x26")' $mcp -run '^TestCallAPINeverSendsWhatAnAssistantMayNotDo$'
mutate "call_api of a read-only connection changes something" internal/mcp/catalogue_api.go \
  's.replace("\treturn runCall(ctx, s, a, readMethods)\n", "\treturn runCall(ctx, s, a, callMethods)\n")' $mcp -run '^TestAReadOnlyConnectionIsOfferedOnlyReadTools$'
mutate "a read-only connection is offered tools that change" internal/mcp/server.go \
  's.replace("\treturn len(t.lacking(held)) == 0\n", "\treturn true\n")' $mcp -run '^TestAReadOnlyConnectionIsOfferedOnlyReadTools$'
mutate "content is not marked as data" internal/mcp/results.go \
  's.replace("out, err := encode(withoutSecrets(content), ContentNotice)", "out, err := encode(withoutSecrets(content), \"\")")' $mcp -run '^(TestAPageComesAsMarkdownMarkedAsDataWrittenByPeople|TestEveryResultWithContentStartsWithTheNotice)$'
mutate "a secret field reaches the result" internal/mcp/results.go \
  's.replace("if slices.Contains(secretFields, strings.ToLower(key)) {", "if slices.Contains(secretFields, strings.ToLower(key)) \x26\x26 false {")' $mcp -run '^TestNoResultHoldsASecret$'
mutate "a Kenwerk secret in text reaches the result" internal/mcp/results.go \
  's.replace("\t\treturn kenwerkSecret.ReplaceAllString(t, hiddenValue)\n", "\t\treturn t\n")' $mcp -run '^TestNoResultHoldsASecret$'
mutate "a tool that deletes does not say so" internal/mcp/tools.go \
  's.replace("\tout.Destructive = !out.ReadOnly \x26\x26 slices.ContainsFunc(", "\tout.Destructive = false \x26\x26 slices.ContainsFunc(")' $mcp -run '^TestToolsThatDeleteOrReachOutsideSayTheyAreDestructive$'
mutate "an id that is none goes into the address" internal/mcp/tools.go \
  's.replace("\t\tif _, err := uuid.Parse(s); err != nil {", "\t\tif _, err := uuid.Parse(s); false \x26\x26 err != nil {")' $mcp -run '^TestArgumentsThatDoNotFitAreRefusedBeforeAnythingIsSent$'
mutate "the arguments are not checked against the schema" internal/mcp/server.go \
  's.replace("\tif err := schema.Validate(map[string]any(a)); err != nil {", "\tif err := schema.Validate(map[string]any(a)); false \x26\x26 err != nil {")' $mcp -run '^TestArgumentsThatDoNotFitAreRefusedBeforeAnythingIsSent$'
mutate "update_page overwrites a newer version" internal/mcp/catalogue_pages.go \
  's.replace("\"base_version\": a.number(\"base_version\")", "\"base_version\": page.CurrentVersion")' $mcp -run '^TestUpdatePageStartsFromTheVersionGiven$'
# Wave CR1 (spec 127): create_page takes a kind.
mutate "create_page of a folder, a link or a database publishes it again" internal/mcp/catalogue_pages.go \
  's.replace("return map[string]any{\"page\": created}, nil", "_ = created")' $mcp -run '^TestCreatePageMakesAFolderALinkAndADatabaseWithOneRequest$'
mutate "create_page of a link entry forgets its address" internal/mcp/catalogue_pages.go \
  's.replace("made[\"link\"] = a.text(\"link\")", "made[\"link\"] = \"\"")' $mcp -run '^TestCreatePageMakesAFolderALinkAndADatabaseWithOneRequest$'
mutate "create_page makes a page of every kind" internal/mcp/catalogue_pages.go \
  's.replace("made[\"kind\"] = kind", "made[\"kind\"] = kindPage")' $mcp -run '^TestCreatePageMakesAFolderALinkAndADatabaseWithOneRequest$'
mutate "create_page makes a page with no text" internal/mcp/catalogue_pages.go \
  's.replace("case kind == kindPage \x26\x26 !hasText:", "case false:")' $mcp -run '^TestCreatePageRefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything$'
mutate "create_page gives a folder or a link entry text it cannot hold" internal/mcp/catalogue_pages.go \
  's.replace("case kind != kindPage \x26\x26 hasText:", "case false:")' $mcp -run '^TestCreatePageRefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything$'
mutate "create_page makes a link entry with no address" internal/mcp/catalogue_pages.go \
  's.replace("case kind == kindLink \x26\x26 a.text(\"link\") == \"\":", "case false:")' $mcp -run '^TestCreatePageRefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything$'
mutate "create_page gives a page or a folder an address it cannot hold" internal/mcp/catalogue_pages.go \
  's.replace("case kind != kindLink \x26\x26 a[\"link\"] != nil:", "case false:")' $mcp -run '^TestCreatePageRefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything$'
mutate "create_page takes a kind that is none" internal/mcp/tools.go \
  's.replace("s.Enum = append(s.Enum, option)", "_ = option")' $mcp -run '^TestCreatePage(RefusesArgumentsThatDoNotGoTogetherBeforeSendingAnything|OffersTheKindsAThePersonCanMake)$'
mutate "the token follows a redirect" internal/mcp/caller.go \
  's.replace("CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },", "CheckRedirect: nil,")' $mcp -run '^TestTheTokenNeverFollowsARedirect$'
mutate "kenwerk mcp takes a token that is not for an assistant" cmd/kenwerk/mcp.go \
  's.replace("if credential.Kind != \"token\" || !credential.Assistant {", "if credential.Kind != \"token\" {")' ./cmd/kenwerk/ -run '^TestKenwerkMCPRefusesATokenThatIsNotForAnAssistant$'
# Spec 096, wave MC4: /mcp over HTTP takes only an assistant's token, and the switch and the approval class hold in the router.
mutate "/mcp reads the session cookie" internal/httpapi/middleware.go \
  's.replace("\t\tif r.URL.Path != mcpPath {\n", "\t\tif true {\n")' $app -run '^TestMCPOverHTTPIgnoresTheSessionCookie$'
mutate "/mcp takes an origin other than the instance's" internal/httpapi/handlers_mcp.go \
  's.replace("origin != \"\" \x26\x26 origin != s.deps.Config.PublicOrigin()", "origin == \"x\"")' $app -run '^TestMCPOverHTTPRefusesAForeignOrigin$'
mutate "/mcp takes a token that is not for an assistant" internal/httpapi/handlers_mcp.go \
  's.replace("\tif !p.Assistant {\n", "\tif false {\n")' $app -run '^TestMCPOverHTTPTakesOnlyATokenForAnAssistant$'
mutate "/mcp offers the tools of every scope the token holds on a read-only instance" internal/httpapi/handlers_mcp.go \
  's.replace("Scopes: scopesInMode(p.Scopes, mode),", "Scopes: p.Scopes,")' $app -run '^TestAnAssistantOnAReadOnlyInstanceOnlyReads$'
mutate "an assistant goes on with assistants off" internal/httpapi/credentials.go \
  's.replace("\tcase mode == settings.AssistantsOff:\n", "\tcase false:\n")' $app -run '^TestMCPOverHTTPRefusesWhenAssistantsAreOff$'
mutate "an assistant changes something on a read-only instance" internal/httpapi/credentials.go \
  's.replace("\tcase mode == settings.AssistantsReadOnly \x26\x26 !isRead(r):\n", "\tcase false:\n")' $app -run '^TestAnAssistantOnAReadOnlyInstanceOnlyReads$'
mutate "the credential route tells an assistant on a read-only instance its changing scopes" internal/httpapi/credentials.go \
  's.replace("\tif mode != settings.AssistantsReadOnly {\n", "\tif true {\n")' $app -run '^TestAnAssistantOnAReadOnlyInstanceOnlyReads$'
# Spec 096, wave MC5: pending actions, approved by the person in a signed-in session.
mutate "a credential that must ask runs the route" internal/httpapi/server.go \
  's.replace("\tcase mustAsk(a, p):\n", "\tcase false:\n")' $app -run '^TestEveryRouteThatAsksMakesAPendingAction$'
mutate "a script's token asks for sharing too" internal/httpapi/approvals.go \
  's.replace("return p.ViaToken \x26\x26 a.ask \x26\x26 (a.sessionOnly || p.Assistant)", "return p.ViaToken \x26\x26 a.ask")' $app -run '^TestAScriptAsksForAdministrationButNotForSharing$'
mutate "a change of Administration does not ask" internal/httpapi/approvals.go \
  's.replace("return strings.HasPrefix(path, adminPathPrefix) \x26\x26 isChange", "return strings.HasPrefix(path, \"/none/\") \x26\x26 isChange")' $httpapi -run '^TestTheApprovalClassIsEveryChangeOfAdministrationAndItsList$'
mutate "a person without the right is asked to approve" internal/httpapi/pending_ask.go \
  's.replace(" || !s.holdsPermission(w, r, a, p) {", " {")' $app -run '^TestAPersonWithoutTheRightIsRefusedNotAsked$'
mutate "an assistant asks for administration while it is not allowed" internal/httpapi/pending_ask.go \
  's.replace("if !p.Assistant || !strings.HasPrefix(r.URL.Path, adminPathPrefix) {", "if true {")' $app -run '^TestAdministrationThroughAssistantsIsOffUntilAConfirmedChange$'
mutate "a request with a secret field waits for approval" internal/httpapi/pending_ask.go \
  's.replace("\tif hasSecretField(v) {\n", "\tif false {\n")' $app -run '^TestARequestThatCannotBeShownIsNotAsked$'
mutate "more than twenty actions of a person wait" internal/pending/pending.go \
  's.replace("\tif open >= MaxOpenPerPerson {\n", "\tif false {\n")' $app -run '^TestAtMostTwentyActionsOfAPersonWait$'
mutate "another person decides an action" internal/httpapi/handlers_pending.go \
  's.replace("\t\treturn a.UserID == p.User.ID, nil\n", "\t\treturn true, nil\n")' $app -run '^TestAnotherPersonCannotOpenOrDecideAPendingAction$'
mutate "the maker of a service account's token approves its action" internal/httpapi/handlers_pending.go \
  's.replace("\treturn !other, err\n", "\t_ = other\n\treturn true, err\n")' $app -run '^TestAServiceAccountsActionGoesToAnotherAdministrator$'
mutate "approving needs no fresh login" internal/httpapi/handlers_pending.go \
  's.replace("approve\", Sensitive(Authenticated()),", "approve\", SessionOnly(Authenticated()),")' $app -run '^TestApprovingNeedsAFreshLogin$'
mutate "approving a change of Administration needs no second factor" internal/httpapi/handlers_pending.go \
  's.replace("\tif confirmed {\n\t\t// One confirmation", "\tif false {\n\t\t// One confirmation")' $app -run '^TestApprovingAChangeOfAdministrationNeedsASecondFactor$'
mutate "an action of an ended credential is approved" internal/pending/pending.go \
  's.replace("\tif !ok {\n\t\treturn ErrChanged()\n", "\tif _ = ok; false {\n\t\treturn ErrChanged()\n")' $app -run '^TestAnActionOfARevokedTokenIsNeverApproved$'
mutate "an approved action is not checked against the router" internal/httpapi/handlers_pending.go \
  's.replace("if !found || route.Pattern != a.Route || !route.Access.CanWait() || route.Access.Scope() == identity.ScopeNone {", "if _ = route; !found {")' $app -run '^TestAPendingActionCannotBecomeANeverRoute$'
mutate "approving ignores that administration through assistants was turned off" internal/httpapi/handlers_pending.go \
  's.replace("\t\treturn section.AdministrationAllowed(), nil\n", "\t\treturn true, nil\n")' $app -run '^TestAdministrationThroughAssistantsIsOffUntilAConfirmedChange$'
mutate "an action runs twice" internal/pending/pending.go \
  's.replace("WHERE id = ANY($1) AND status = \x27pending\x27 AND ends_at > now()", "WHERE id = ANY($1) AND ends_at > now()")' $app -run '^TestAPendingActionRunsOnlyOnce$'
mutate "an action runs after its end" internal/pending/pending.go \
  's.replace("WHERE id = ANY($1) AND status = \x27pending\x27 AND ends_at > now()", "WHERE id = ANY($1) AND status = \x27pending\x27")' $app -run '^TestAPendingActionEndsAfterTenMinutes$'
mutate "an action runs with a changed body" internal/pending/pending.go \
  's.replace("\t\tif !bytes.Equal(a.Digest, Digest(a.Method, a.Path, a.Query, a.Body)) {\n", "\t\tif false {\n")' $app -run '^TestAChangedBodyNeverRuns$'
mutate "a batch mixes two credentials" internal/pending/pending.go \
  's.replace(" || a.CredentialID != claimed[0].CredentialID {", " {")' $app -run '^TestABatchOfAnotherCredentialIsRefusedWhole$'
mutate "another credential reads the result" internal/pending/pending.go \
  's.replace("FROM pending_actions WHERE id = $1 AND credential_id = $2\",\n\t\tid, credentialID", "FROM pending_actions WHERE id = $1 OR credential_id = $2\",\n\t\tid, credentialID")' $app -run '^TestAResultIsForTheCredentialThatAskedAlone$'
mutate "an approved run leaves the credential's space limit" internal/httpapi/pending_run.go \
  's.replace("permissions.WithCredentialSpaces(ctx, principal.User.ID, a.Spaces)", "permissions.WithCredentialSpaces(ctx, principal.User.ID, nil)")' $app -run '^TestAnApprovalStaysInsideTheSpacesOfTheCredential$'
mutate "an approved run does not name the credential" internal/httpapi/pending_run.go \
  's.replace("\tprincipal.Approved = \x26via\n", "")' $app -run '^TestAnApprovedActionNamesTheCredentialAndTheSession$'
mutate "a secret is kept for the credential" internal/httpapi/pending_run.go \
  's.replace("if a.SecretAnswer || (status", "if (status")' $httpapi -run '^TestACredentialKeepsNoSecretAndNoFile$'
mutate "administration through assistants is turned on without a confirmed change" internal/settings/assistants.go \
  's.replace("if a.Administration \x26\x26 !stored.(*Assistants).Administration \x26\x26 !c.Confirmed {", "if false {")' $app -run '^TestAdministrationThroughAssistantsIsOffUntilAConfirmedChange$'
mutate "an app is offered admin:write while administration through assistants is off" internal/assistants/consent.go \
  's.replace("if identity.ClassicScopeOf(scope) == identity.ScopeAdminWrite \x26\x26 !a.AdministrationAllowed() {", "if false {")' $app -run '^TestAdminWriteIsOfferedOnlyWhileAdministrationThroughAssistantsIsAllowed$'
mutate "an ended connection's action is approved" internal/assistants/grants.go \
  's.replace("WHERE g.id = $1 AND g.ended_at IS NULL AND g.ends_at > now()", "WHERE g.id = $1")' $app -run '^TestAConnectionOfAnAppAsksAndThePersonApproves$'
mutate "a request with a field ending in a secret's name waits for approval" internal/httpapi/pending_ask.go \
  's.replace("return key == name || strings.HasSuffix(key, \"_\"+name)", "return key == name")' $httpapi -run '^TestASecretFieldIsFoundAtAnyDepth$'
mutate "an answer with a link is kept for the credential" internal/httpapi/pending_run.go \
  's.replace("\x26\x26 answerHoldsSecret(body)) {", "\x26\x26 false) {")' $httpapi -run '^TestACredentialKeepsNoSecretAndNoFile$'
mutate "a pending action of an example person is stored" internal/db/migrations/0084_pending_actions.sql \
  's.replace("BEFORE INSERT OR UPDATE OF user_id ON pending_actions", "BEFORE UPDATE OF asker_name ON pending_actions")' $app -run '^TestTheDatabaseRefusesEveryCredentialOfAnExamplePerson$'
mutate "a call that comes back is sent again" internal/mcp/server.go \
  's.replace("if state := req.Params.RequestState; state != \"\" {", "if state := req.Params.RequestState; false \x26\x26 state != \"\" {")' $app -run '^TestACallThatComesBackBeforeTheApprovalIsNotSentAgain$'
# Spec 096, wave MC5b: what an approval guarantees at the moment it is given.
mutate "an approval does not hold the token it checks" internal/identity/approvals.go \
  's.replace("\t\tFOR SHARE OF t, u`, tokenID)", "`, tokenID)")' $app -run '^TestATokenRevokedWhileItsActionIsApprovedNeverRuns$'
mutate "an approval does not hold the connection it checks" internal/assistants/grants.go \
  's.replace("\t\tFOR SHARE OF g, u`, id)", "`, id)")' $app -run '^TestAConnectionEndedWhileItsActionIsApprovedNeverRuns$'
mutate "a service account's token without a known maker asks" internal/httpapi/pending_ask.go \
  's.replace("if ask.ServiceAccount \x26\x26 facts.Maker == nil {", "if false {")' $app -run '^TestAServiceAccountsTokenWithoutAKnownMakerCannotAsk$'
mutate "a waiting action of a token without a known maker is approved" internal/httpapi/handlers_pending.go \
  's.replace("\t\tif facts.Maker == nil {\n\t\t\treturn errMakerUnknown()\n", "\t\tif _ = facts; false {\n\t\t\treturn errMakerUnknown()\n")' $app -run '^TestAWaitingActionOfATokenWithoutAKnownMakerIsNotApproved$'
mutate "a service account's approved request runs with its approver's rights" internal/httpapi/pending_run.go \
  's.replace("\tif a.ServiceAccount {\n\t\taccount, err", "\tif false {\n\t\taccount, err")' $app -run '^TestAServiceAccountsApprovedRequestRunsWithinTheAccountsOwnRights$'
mutate "the approver of a service account's request needs no right of the route" internal/httpapi/handlers_pending.go \
  's.replace("\tif !held {\n\t\treturn apperr.Forbidden()\n", "\tif _ = held; false {\n\t\treturn apperr.Forbidden()\n")' $app -run '^TestAnApproverNeedsTheRightOfTheRouteForAServiceAccount$'
mutate "an approved run does not name its approver" internal/httpapi/pending_run.go \
  's.replace("via.ApprovedInSession, via.PendingActionID, via.ApprovedBy = approver.SessionID.String(), a.ID.String(), approver.User.ID.String()", "via.ApprovedInSession, via.PendingActionID = approver.SessionID.String(), a.ID.String()")' $app -run '^TestAServiceAccountsActionGoesToAnotherAdministrator$'
mutate "a token a service account makes in an approved request is the account's make" internal/identity/tokens.go \
  's.replace("if via := c.Meta.Via; via != nil \x26\x26 via.ApprovedBy != \"\" {", "if via := c.Meta.Via; false \x26\x26 via != nil {")' $app -run '^TestATokenMadeInAnAccountsApprovedRequestIsTheApproversMake$'
mutate "a person with only a passkey is told about codes" internal/httpapi/handlers_pending.go \
  's.replace("\tif onlyPasskeys {\n", "\tif _ = onlyPasskeys; false {\n")' $app -run '^TestAPasskeyOnlyPersonConfirmsTheApprovalWithAPasskey$'
mutate "any fresh session counts as a passkey confirmation" internal/identity/tokens.go \
  's.replace("if method != nil \x26\x26 *method == ConfirmedByPasskey \x26\x26 fresh {", "if true {")' $app -run '^TestAPasskeyOnlyPersonConfirmsTheApprovalWithAPasskey$'
# Spec 096, wave MC4b: the authorization server for the apps of assistants.
assistants=./internal/assistants/
mutate "the OAuth 2.1 profile is not applied" internal/assistants/assistants.go \
  's.replace("\tcompose.ApplyOAuth21Profile(config)\n", "\t_ = compose.ApplyOAuth21Profile\n")' $app -run '^TestAnAppMustUsePKCEWithS256$'
mutate "a used code reads as new" internal/assistants/store.go \
  's.replace("\tif used != nil {\n\t\tnoteReuse(ctx, reuseOfCode)", "\tif false {\n\t\tnoteReuse(ctx, reuseOfCode)")' $app -run '^TestACodeWorksOnceAndItsSecondUseEndsWhatTheFirstGave$'
mutate "a rotated refresh token reads as unused" internal/assistants/store.go \
  's.replace("\tcase rotated != nil:\n", "\tcase false:\n")' $app -run '^TestARefreshTokenRotatesAndItsReuseEndsTheConnection$'
mutate "a reused code or refresh token leaves its connection" internal/assistants/store.go \
  's.replace("\t\treturn endGrant(ctx, tx, identity.SystemCaller(auditComponent), reason, grant)\n", "\t\t_ = reason\n\t\treturn nil\n")' $app -run '^TestACodeWorksOnceAndItsSecondUseEndsWhatTheFirstGave$'
mutate "a redirect address on the same computer matches on any port" internal/assistants/clients.go \
  's.replace("func (c *client) GetApplicationType() string { return \"web\" }", "func (c *client) GetApplicationType() string { return \"native\" }")' $app -run '^TestTheRedirectAddressMustMatchExactly$'
mutate "/mcp takes a token issued for another resource" internal/assistants/grants.go \
  's.replace("\tif !slices.Contains(stored.GrantedResource, s.resource) {\n", "\tif slices.Contains(stored.GrantedResource, \"\") {\n")' $app -run '^TestAWrongResourceIsRefused$'
mutate "/mcp takes a token of a connection past its end" internal/assistants/grants.go \
  's.replace("AND g.ended_at IS NULL AND g.ends_at > now()\n\t\t  AND u.status", "AND g.ended_at IS NULL\n\t\t  AND u.status")' $app -run '^TestAnEndedOrExpiredConnectionIsRefusedAtMCP$'
mutate "/mcp takes a token of a disabled person" internal/assistants/grants.go \
  's.replace("AND u.status = '"'"'active'"'"' AND (u.expires_at", "AND (u.expires_at")' $app -run '^TestAnEndedOrExpiredConnectionIsRefusedAtMCP$'
mutate "a connection reaches every space" internal/assistants/grants.go \
  's.replace("\t\tg.Scopes, g.Spaces)", "\t\tg.Scopes, nil)")' $app -run '^TestAConnectionReachesNoMoreThanItsScopesAndSpaces$'
mutate "a connection holds more scopes than approved" internal/assistants/grants.go \
  's.replace("\t\tg.Scopes, g.Spaces)", "\t\tappend(g.Scopes, \"content:write\"), g.Spaces)")' $app -run '^TestAConnectionReachesNoMoreThanItsScopesAndSpaces$'
mutate "consent gives a scope the screen did not offer" internal/assistants/consent.go \
  's.replace("\t\tif !slices.Contains(offered, scope) {\n", "\t\tif false {\n")' $app -run '^TestReadingAdministrationIsOfferedOnlyToATrustedApp$'
mutate "Cancel connects the app" internal/assistants/consent.go \
  's.replace("\tif !d.Approve {\n", "\tif false {\n")' $app -run '^TestRefusingConsentIssuesNothing$'
mutate "the consent screen takes an answer without its ticket" internal/assistants/consent.go \
  's.replace("\tif !s.ticketHolds(d.Ticket, who, d.Query, time.Now()) {\n", "\tif false {\n")' $app -run '^TestTheConsentFormIsBoundToItsSessionAndRequest$'
mutate "a consent ticket holds in another session" internal/assistants/consent.go \
  's.replace("\tmac.Write(who.SessionID[:])\n", "")' $assistants -run '^TestAConsentTicketHoldsOnlyForItsSessionRequestAndTime$'
mutate "an app skips consent with prompt=none" internal/assistants/consent.go \
  's.replace("\tif slices.Contains(strings.Fields(form.Get(\"prompt\")), \"none\") {\n", "\tif false {\n")' $app -run '^TestAnAppCannotSkipConsent$'
mutate "a published app connects where only added apps may" internal/assistants/clients.go \
  's.replace("\tif a.ClientsInForce() == settings.AssistantClientsRegistered {\n", "\tif false {\n")' $assistants -run '^TestThePolicyOfTheAdministrationHoldsBeforeAnythingIsFetched$'
mutate "a published app of a blocked domain connects" internal/assistants/clients.go \
  's.replace("\tif a.Blocks(id.Hostname()) {\n", "\tif false {\n")' $assistants -run '^TestThePolicyOfTheAdministrationHoldsBeforeAnythingIsFetched$'
mutate "a removed app keeps its connections" internal/assistants/clients.go \
  's.replace("\t\treturn endClientGrants(ctx, tx, c, reasonClientRemoved, clientID)\n", "\t\treturn nil\n")' $app -run '^TestAppsAndConnectionsInTheAdministration$'
mutate "a person ends the connection of someone else" internal/assistants/grants.go \
  's.replace(" || (err == nil \x26\x26 owner != c.UserID)", "")' $app -run '^TestAppsAndConnectionsInTheAdministration$'
mutate "an access token of a connection works at the API" internal/httpapi/handlers_oauth.go \
  's.replace("s.deps.Assistants == nil || r.URL.Path != mcpPath", "s.deps.Assistants == nil")' $app -run '^TestAnAccessTokenWorksOnlyAtMCP$'
mutate "ending the other sessions leaves the connections" internal/httpapi/handlers_identity.go \
  's.replace("\tif err := s.endGrantsWithSessions(r); err != nil {\n", "\tif err := error(nil); err != nil {\n")' $app -run '^TestEndingTheOtherSessionsEndsTheConnections$'
# Spec 092: only the holder of a rule changes it, a test runs as its caller, and conditions need a page.
mutate "someone who does not hold a rule changes it" internal/automation/service.go \
  's.replace("\tcase held:\n\t\treturn s.change(", "\tcase held || true:\n\t\treturn s.change(")' $app -run '^TestSomeoneWhoDoesNotHoldARuleCannotChangeWhatItDoes$'
mutate "an owner holds a rule after losing the right to lend its account" internal/automation/service.go \
  's.replace("if err != nil || !isAdmin {\n\t\treturn held, err", "if err != nil || (!isAdmin \x26\x26 false) {\n\t\treturn held, err")' $app -run '^TestTheAdministratorWhoChoseAServiceAccountHoldsTheRule$'
mutate "someone who does not hold a rule switches it on" internal/automation/service.go \
  's.replace("if in.Enabled || !same || name != r.Name || otherAccount || !details.none() {", "if !same || name != r.Name || otherAccount || !details.none() {")' $app -run '^TestSomeoneWhoDoesNotHoldARuleCanSwitchItOffAndDeleteIt$'
mutate "someone who does not hold a rule renames it" internal/automation/service.go \
  's.replace("if in.Enabled || !same || name != r.Name || otherAccount || !details.none() {", "if in.Enabled || !same || otherAccount || !details.none() {")' $app -run '^TestSomeoneWhoDoesNotHoldARuleCannotChangeWhatItDoes$'
mutate "a rule taken over keeps acting as before" internal/automation/service.go \
  's.replace("name, false, in.Definition, c.UserID, account", "name, false, in.Definition, c.UserID, previous.AccountID\n\t_ = account")' $app -run '^TestATakeOverMakesTheRuleActAsWhoeverTookItOver$'
mutate "a rule taken over stays on" internal/automation/service.go \
  's.replace("SET name = $2, enabled = false, definition = $3, trigger = $4, owner_id = $5,", "SET name = $2, enabled = true, definition = $3, trigger = $4, owner_id = $5,")' $app -run '^TestATakeOverMakesTheRuleActAsWhoeverTookItOver$'
mutate "a rule taken over keeps its incoming address" internal/automation/service.go \
  's.replace("\"DELETE FROM automation_hooks WHERE rule_id = $1\"", "\"DELETE FROM automation_hooks WHERE rule_id = $1 AND false\"")' $app -run '^TestATakeOverMakesTheRuleActAsWhoeverTookItOver$'
mutate "the previous holder is not told of a take-over" internal/automation/service.go \
  's.replace("\t\treturn s.tellHolders(ctx, tx, c, previous, \"taken_over\")\n", "\t\treturn nil\n")' $app -run '^TestATakeOverMakesTheRuleActAsWhoeverTookItOver$'
mutate "a test run reads pages as the rule's account" internal/automation/run.go \
  's.replace("\tif !held {\n\t\tr.caller.UserID = c.UserID", "\tif !held \x26\x26 false {\n\t\tr.caller.UserID = c.UserID")' $app -run '^TestATestRunBySomeoneElse'
mutate "a lookup reads pages as the rule's account" internal/automation/run.go \
  's.replace("LIMIT $6`, r.caller.UserID, r.rule.SpaceID,", "LIMIT $6`, r.rule.AccountID, r.rule.SpaceID,")' $app -run '^TestATestRunBySomeoneElseReadsPagesAsThem$'
mutate "a test step asks what the rule's account may do" internal/automation/actions.go \
  's.replace("s.Perms.CheckPage(ctx, s.Pool, r.caller.UserID, *page, action, uuid.Nil)", "s.Perms.CheckPage(ctx, s.Pool, r.rule.AccountID, *page, action, uuid.Nil)")' $app -run '^TestATestRunBySomeoneElseSaysWhatTheyMayNotDo$'
mutate "conditions without a page hold" internal/automation/run.go \
  's.replace("return d.Conditions != nil \x26\x26 pageID == nil", "return false")' $app -run '^TestARunWithoutAPageDoesNothingWhenTheRuleHasConditions$'
mutate "conditions under a trigger without a page are no problem" internal/automation/definition.go \
  's.replace("\t\tif !d.Trigger.bringsPage() {\n", "\t\tif false {\n")' ./internal/automation/ -run '^TestConditionsNeedATriggerThatBringsAPage$'
# Spec 093: only the holder of a rule gives it an incoming address or starts it by hand.
mutate "someone who does not hold a rule makes its incoming address" internal/automation/service.go \
  's.replace("\tif err := s.requireHolder(ctx, c, r); err != nil {\n\t\treturn \"\", err\n\t}\n", "")' $app -run '^TestOnlyTheHolderOfARuleMakesItsIncomingAddress$'
mutate "someone who does not hold a rule starts it by hand" internal/automation/match.go \
  's.replace("\t\tif err := s.requireHolder(ctx, c, r); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run '^TestOnlyTheHolderStarts'
mutate "the holder check lets everyone through" internal/automation/service.go \
  's.replace("\tif !held {\n\t\treturn errHeld()\n\t}\n", "\tif !held \x26\x26 false {\n\t\treturn errHeld()\n\t}\n")' $app -run '^TestOnlyTheHolder'
mutate "by hand an instance rule starts outside its spaces" internal/automation/match.go \
  's.replace("if otherSpace || !r.Definition.reaches(\x26space) {", "if otherSpace {")' $app -run '^TestByHandAnInstanceRuleStartsOnlyInItsSpaces$'
# Spec 091, wave AR1: the check of the screen of cards, what a card may name, and the refusals
# the screen relies on.
mutate "the check of a rule works while the cards are off" internal/httpapi/handlers_rules.go \
  's.replace("return on(s.experimental(features.ExperimentalRuleCards, next))", "return on(next)")' $app -run '^TestTheRuleCardsAreOffUntilBothPartsAreOn$'
mutate "the screens offer the cards while automation is off" internal/httpapi/handlers.go \
  's.replace("slices.Contains(experimental.On, features.ExperimentalAutomation) \x26\x26\n\t\t\tslices.Contains(experimental.On, features.ExperimentalRuleCards)", "slices.Contains(experimental.On, features.ExperimentalRuleCards)")' $app -run '^TestTheRuleCardsAreOffUntilBothPartsAreOn$'
mutate "the check of a rule skips the rule on rules" internal/automation/check.go \
  's.replace("\tif err := s.mayManage(ctx, c, spaceID); err != nil {\n\t\treturn Checked{}, err\n\t}\n", "")' $app -run '^TestOnlyThoseWhoManageRulesMayCheckOne$'
mutate "a card names a page its viewer may not see" internal/pages/sets.go \
  's.replace("if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.ActionPageView, uuid.Nil); err != nil {\n\t\tif _, refused := apperr.As(err); refused {", "if err := error(nil); err != nil {\n\t\tif _, refused := apperr.As(err); refused {")' $app -run '^TestARuleCardNeverNamesWhatItsViewerMayNotSee$'
mutate "a card names a space its viewer may not see" internal/spaces/spaces.go \
  's.replace("if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, id, permissions.SpaceView); err != nil {\n\t\treturn \"\", err", "if err := error(nil); err != nil {\n\t\treturn \"\", err")' $app -run '^TestARuleCardNeverNamesWhatItsViewerMayNotSee$'
mutate "a rule without a trigger is stored" internal/automation/service.go \
  's.replace("if strings.TrimSpace(d.Trigger.Kind) == \"\" {", "if false {")' $app -run '^TestARuleWithoutATriggerCannotBeSaved$'
mutate "a rule that is not ready is switched on" internal/automation/service.go \
  's.replace("\tif len(checked.Problems) == 0 {\n\t\treturn nil\n\t}\n\tfields", "\tif true {\n\t\treturn nil\n\t}\n\tfields")' $app -run '^TestSwitchingOnARuleThatIsNotReadyNamesItsProblems$'
mutate "a rule tells someone else they hold it" internal/automation/service.go \
  's.replace("rules[i].YouHold = held[i]", "rules[i].YouHold = held[i] || true")' $app -run '^TestARuleSaysWhoHoldsIt$'
mutate "the items of an all group share one problem" internal/automation/definition.go \
  's.replace("if c.Kind != CondAll || len(c.Items) == 0 {", "if true {")' ./internal/automation/ -run '^TestEachItemOfAnAllTreeHasItsOwnProblem$'
# Spec 121, wave AU4: the For each step, its sets, and the format of a rule.
mutate "a set lists pages its account may not see" internal/pages/rule_pages.go \
  's.replace("JOIN perm_listed_pages($1, $2) v ON v.page_id = p.id", "LEFT JOIN perm_listed_pages($1, $2) v ON v.page_id = p.id")' $app -run '^TestASetListsOnlyWhatTheAccountMaySee$'
mutate "a set of pages with tasks lists pages its account may not see" internal/tasks/tasks.go \
  's.replace("JOIN perm_listed_pages($1, $2) v ON v.page_id = t.page_id", "LEFT JOIN perm_listed_pages($1, $2) v ON v.page_id = t.page_id")' $app -run '^TestPagesWithTasksListsOnlyPagesWithOpenTasks$'
mutate "a set of an instance rule leaves its spaces" internal/automation/foreach_run.go \
  's.replace("q := pages.RuleQuery{SpaceID: r.rule.SpaceID, Spaces: spaces, Limit: maxLookupPages}", "q := pages.RuleQuery{SpaceID: r.rule.SpaceID, Limit: maxLookupPages}")' $app -run '^TestASetOfAnInstanceRuleStaysInItsSpaces$'
mutate "the conditions of a For each step are not judged" internal/automation/foreach_run.go \
  's.replace("held, unjudged = when.holds(f, s.now())\n\treturn held, unjudged, nil", "_ = f\n\treturn true, \"\", nil")' $app -run '^TestTheConditionsOfAForEachJudgeEachPage$'
mutate "a refusal on one page fails the whole run" internal/automation/foreach_run.go \
  's.replace("if note := refusal(err); note != \"\" {", "if note := \"\"; note != \"\" {")' $app -run '^TestARefusalOnOnePageSkipsOnlyThatPage$'
mutate "a For each step goes past the 50 actions of a run" internal/automation/foreach_run.go \
  's.replace("if r.actions >= maxActions {", "if false {").replace("if r.actions > maxActions {", "if false {")' $app -run '^TestAForEachStopsAtFiftyActionsAcrossItsRounds$'
mutate "a run tried again repeats a step of a For each step" internal/automation/foreach_run.go \
  's.replace("if r.finished(key) {", "if false {")' $app -run '^TestARunTriedAgainRepeatsNoStepOfAForEach$'
mutate "a rule of format 2 is saved while an older release runs" internal/automation/service.go \
  's.replace("return s.Features.RefuseFormatWhileOlderReleaseRuns(ctx)", "return nil")' $app -run '^TestARuleOfFormatTwoWaitsWhileAnOlderReleaseRuns$'
mutate "switching off a rule of format 2 is held while an older release runs" internal/automation/service.go \
  's.replace("err != nil || same {", "err != nil || same \x26\x26 false {")' $app -run '^TestARuleOfFormatTwoWaitsWhileAnOlderReleaseRuns$'
mutate "a rule of a newer format is read without what it does not know" internal/automation/service.go \
  's.replace("if in.Format > formatNewest {", "if false {")' $app -run '^TestTheFormatIsWorkedOutNeverTaken$'
mutate "the format of a rule is taken from the client" internal/automation/service.go \
  's.replace("s.scheduleFrom(r.Definition), r.Definition.Format(),\n\t\tr.Description", "s.scheduleFrom(r.Definition), 1,\n\t\tr.Description")' $app -run '^TestTheFormatIsWorkedOutNeverTaken$'
mutate "a For each step is of format 1" internal/automation/format.go \
  's.replace("actionFormats = map[string]int{ActForEach: 2,", "actionFormats = map[string]int{ActForEach: 1,")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
mutate "a For each step holds a For each step" internal/automation/foreach.go \
  's.replace("case ActForEach:\n\t\treturn fault{code: \"nested_for_each\"", "case \"\":\n\t\treturn fault{code: \"nested_for_each\"")' ./internal/automation/ -run '^TestAForEachHoldsNoForEach$'
mutate "Find pages goes inside a For each step" internal/automation/foreach.go \
  's.replace("case ActFind:\n\t\treturn fault{code: \"find_in_for_each\"", "case \"\":\n\t\treturn fault{code: \"find_in_for_each\"")' ./internal/automation/ -run '^TestFindPagesCannotGoInsideAForEach$'
mutate "the steps inside a For each step do not count toward the 50" internal/automation/definition.go \
  's.replace("if d.stepCount() > maxActions {", "if len(d.Actions) > maxActions {")' ./internal/automation/ -run '^TestStepsInsideAForEachCountTowardTheFifty$'
mutate "a related set fits a trigger without a page" internal/automation/foreach.go \
  's.replace("a.Set.Kind == SetRelated \x26\x26 !t.bringsPage()", "a.Set.Kind == SetRelated \x26\x26 false")' ./internal/automation/ -run '^TestARelatedSetNeedsATriggerThatGivesAPage$'
# Wave AU6 (spec 121): the conditions that compare, look at a page, at a person and at a search.
# A search is read strictly, never as the box would read it, and as the person the run reads as.
mutate "a strict query falls back to plain words" internal/search/strict.go \
  's.replace("if e := strictCheck(input); e != nil {", "if e := strictCheck(input); e != nil \x26\x26 false {")' ./internal/search/ -run '^TestAStrict'
mutate "a strict query with an open quote is read" internal/search/strict.go \
  's.replace("if unclosed > 0 {", "if false {")' ./internal/search/ -run '^TestAStrict'
mutate "a strict query may use template:" internal/search/strict.go \
  's.replace("t.kind == tokenField \x26\x26 t.field == \"template\"", "t.kind == tokenField \x26\x26 t.field == \"\"")' ./internal/search/ -run '^TestAStrict'
mutate "a strict query may be empty" internal/search/strict.go \
  's.replace("if len(tokens) == 0 {", "if false {")' ./internal/search/ -run '^TestAStrict'
mutate "what is left after a strict query is ignored" internal/search/strict.go \
  's.replace("if p.at < len(tokens) \x26\x26 p.err == nil {", "if false {")' ./internal/search/ -run '^TestAStrict'
mutate "what the parser refused is read anyway" internal/search/strict.go \
  's.replace("if p.err != nil {\n\t\treturn p.err", "if false {\n\t\treturn p.err")' ./internal/search/ -run '^TestAStrict'
mutate "a filter after OR is read" internal/search/language.go \
  's.replace("if len(parts) > 1 \x26\x26 len(p.filters) > filters {", "if false {")' ./internal/search/ -run '^TestAStrict'
mutate "a filter after NOT is read" internal/search/language.go \
  's.replace("if len(p.filters) > filters {\n\t\tp.note(ReasonFilterNegated", "if false {\n\t\tp.note(ReasonFilterNegated")' ./internal/search/ -run '^TestAStrict'
mutate "a filter typed twice is read" internal/search/language.go \
  's.replace("if p.seen[t.field] {", "if false {")' ./internal/search/ -run '^TestAStrict'
mutate "a leading wildcard is dropped without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonLeadingWildcard, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "too many words are left out without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonTooManyWords, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "too many wildcards are left out without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonTooManyWildcards, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "an empty field is a plain word without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonEmptyField, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "what is left after a strict query is read as plain words, seen by the seeds of the fuzz test" internal/search/strict.go \
  's.replace("if p.at < len(tokens) \x26\x26 p.err == nil {", "if false {")' ./internal/search/ -run '^(FuzzStrictQueryIsEitherRefusedOrReadAsTheBoxReadsIt|TestAStrictQueryMeansWhatTheBoxMeans)$'
mutate "what the parser refused is read as plain words, seen by the seeds of the fuzz test" internal/search/strict.go \
  's.replace("if p.err != nil {\n\t\treturn p.err", "if false {\n\t\treturn p.err")' ./internal/search/ -run '^(FuzzStrictQueryIsEitherRefusedOrReadAsTheBoxReadsIt|TestAStrictQueryMeansWhatTheBoxMeans)$'
mutate "a word with no letters is dropped without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonWordWithoutLetters, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "a wildcard inside quotes is dropped without a word" internal/search/language.go \
  's.replaceAll("p.note(ReasonWildcardInQuotes, p.cur)", "_ = p.cur")' ./internal/search/ -run '^TestAStrict'
mutate "a pattern that compiles to a huge program is run" internal/automation/compare.go \
  's.replace("if size > maxPatternInstructions {", "if size > maxPatternInstructions \x26\x26 false {")' ./internal/automation/ -run '^TestAPatternThatCompilesToAHugeProgramIsRefused$'
mutate "a pattern may close the wrapper that makes it match the whole text" internal/automation/compare.go \
  's.replace("if _, err := syntax.Parse(pattern, syntax.Perl); err != nil {", "if false {")' ./internal/automation/ -run '^TestAPatternCannotBreakOutOfTheWholeTextWrapper$'
mutate "a query asked about one page lets author: through" internal/search/match.go \
  's.replace("if len(parsed.Authors) > 0 \x26\x26 !q.MayNamePeople {", "if false {")' $app -run '^TestAQuery'
mutate "a query asked about one page sees a page the person may not" internal/search/match.go \
  's.replace("perm_visible_pages($1, $17) v WHERE v.page_id = $18", "(SELECT id AS page_id FROM pages, (SELECT $1::uuid, $17::uuid[]) x) v WHERE v.page_id = $18")' $app -run '^TestAQuery'
mutate "a query is asked as the account of the rule" internal/automation/query_condition.go \
  's.replace("s.Search.Matches(ctx, r.caller.UserID, search.MatchQuery{", "s.Search.Matches(ctx, r.rule.AccountID, search.MatchQuery{")' $app -run '^TestAQuery'
mutate "a query is asked as nobody" internal/automation/query_condition.go \
  's.replace("s.Search.Matches(ctx, r.caller.UserID, search.MatchQuery{", "s.Search.Matches(ctx, uuid.Nil, search.MatchQuery{")' $app -run '^TestAQuery'
mutate "a query may name an author whoever the person is" internal/automation/query_condition.go \
  's.replace("MayNamePeople: mayName,", "MayNamePeople: mayName || true,")' $app -run '^TestAQuery'
mutate "an archived page is not found by a query" internal/automation/query_condition.go \
  's.replace("IncludeArchived: true})", "IncludeArchived: false})")' $app -run '^TestAQuery'
mutate "a refused author: fails the run" internal/automation/query_condition.go \
  's.replace("case errors.Is(err, search.ErrCannotNamePeople):", "case false:")' $app -run '^TestAQuery'
mutate "a query nobody asked about holds" internal/automation/query_condition.go \
  's.replace("case !asked:\n\t\treturn j.cannot(reasonQueryNotClear)", "case !asked \x26\x26 false:\n\t\treturn j.cannot(reasonQueryNotClear)")' ./internal/automation/ -run '^TestAQueryHoldsWhatTheSearchSaidAndNothingElse$'
mutate "the right to see profiles is asked for every page" internal/automation/query_condition.go \
  's.replace("if r.mayName != nil {", "if false {")' $app -run '^TestTheConditionsOfAU6StayWithinTheirQueryBudget$'
mutate "a query that stands twice is asked twice" internal/automation/query_condition.go \
  's.replace("item.Kind == CondQuery \x26\x26 !slices.Contains(out, item.Value)", "item.Kind == CondQuery \x26\x26 (!slices.Contains(out, item.Value) || true)")' $app -run '^TestTheConditionsOfAU6StayWithinTheirQueryBudget$'
mutate "a rule holds a fourth query" internal/automation/query_condition.go \
  's.replace("return n > maxQueryConditions", "return n > maxQueryConditions+1")' ./internal/automation/ -run '^TestARuleHoldsAtMostThreeQueries$'
mutate "a query of any length is stored" internal/automation/query_condition.go \
  's.replace("len([]rune(c.Value)) > maxQueryRunes", "len([]rune(c.Value)) > maxQueryRunes*2")' ./internal/automation/ -run '^TestAConditionOfWaveAU6SaysWhatIsWrongWithIt$'
mutate "a query the box would change is stored" internal/automation/query_condition.go \
  's.replace("if errors.As(err, \x26syntax) {\n\t\treturn fault{code: \"query_not_understood\"", "if errors.As(err, \x26syntax) \x26\x26 false {\n\t\treturn fault{code: \"query_not_understood\"")' ./internal/automation/ -run '^TestAQueryThatCannotBeUnderstoodSaysWhereAndWhy$'
mutate "a pattern of any length is compiled" internal/automation/compare.go \
  's.replace("if utf8.RuneCountInString(pattern) > maxPatternRunes {", "if false {")' ./internal/automation/ -run '^TestAPattern'
mutate "a pattern that matches as a whole matches a part" internal/automation/compare.go \
  's.replace("\tif whole {\n", "\tif false {\n")' ./internal/automation/ -run '^TestAPatternThatMatchesAsAWholeMatchesTheWholeText$'
mutate "a pattern is read with capital letters apart without being told" internal/automation/compare.go \
  's.replace("\tif !matchCase {\n\t\tpattern", "\tif false {\n\t\tpattern")' ./internal/automation/ -run '^Test(TextComparisonsIgnoreCase|APattern)'
mutate "a value filled into a pattern is not escaped" internal/automation/compare_condition.go \
  's.replace("second = expand(c.Second, quotePlaceholders(j.f.values))", "second = expand(c.Second, j.f.values)")' ./internal/automation/ -run '^TestAValueFilledInto'
mutate "a value filled into a row of a page is not escaped" internal/automation/page_condition.go \
  's.replace("return expand(p.Value, quotePlaceholders(f.values))", "return expand(p.Value, f.values)")' ./internal/automation/ -run '^TestAValueFilledInto'
mutate "the first value is read without limit" internal/automation/compare.go \
  's.replace("if utf8.RuneCountInString(text) <= maxComparedRunes {", "if true {")' ./internal/automation/ -run '^TestAPatternIsLinearAndBounded$'
mutate "a number may have any number of digits" internal/automation/compare.go \
  's.replace("maxNumberDigits  = 15", "maxNumberDigits  = 40")' ./internal/automation/ -run '^TestAValueThatIsNoNumberIsNeverReadAsOne$'
mutate "a day may be written at any length" internal/automation/compare.go \
  's.replace("if utf8.RuneCountInString(text) > maxDateRunes {", "if false {")' ./internal/automation/ -run '^TestAValueThatIsNoDayIsNeverReadAsOne$'
mutate "an empty second value asks nothing of any comparison" internal/automation/compare.go \
  's.replace("if second == \"\" \x26\x26 !slices.Contains(", "if false \x26\x26 !slices.Contains(")' ./internal/automation/ -run '^TestAnEmptySecondValueTestsForNothingOnlyWhereThatMeansSomething$'
mutate "two values that cannot be put in order are judged" internal/automation/compare.go \
  's.replace("return false, reasonNotComparable\n\t}\n\tswitch how {", "return false, \"\"\n\t}\n\tswitch how {")' ./internal/automation/ -run '^TestTwoValuesAreOnlyPutInOrderWhenBothAreNumbersOrBothDays$'
mutate "a condition that cannot be judged is not remembered" internal/automation/judge.go \
  's.replace("\tif j.unjudged == \"\" {\n\t\tj.unjudged = reason\n\t}\n", "")' ./internal/automation/ -run '^TestAConditionThatCannotBeJudgedIsNeverTurnedIntoAYesByNot$'
mutate "a tree that cannot be judged is read as its answer" internal/automation/judge.go \
  's.replace("\tif j.unjudged != \"\" {\n\t\treturn false, j.unjudged\n\t}\n\treturn held, \"\"", "\treturn held, \"\"")' ./internal/automation/ -run '^TestAConditionThatCannotBeJudgedIsNeverTurnedIntoAYesByNot$'
mutate "a person who is not there is one of the people" internal/automation/person_condition.go \
  's.replace("if id == uuid.Nil {", "if false {")' ./internal/automation/ -run '^TestAPersonWhoIsNotThereCannotBeJudged$'
mutate "a person is in every group" internal/automation/person_condition.go \
  's.replace("slices.Contains(j.f.groupsOf[id], group)", "true")' ./internal/automation/ -run '^TestAPersonConditionHoldsForThePeopleAndTheMembersOfTheGroups$'
mutate "a person condition holds for more than 20 people" internal/automation/person_condition.go \
  's.replace("len(c.People) > maxPeoplePerSubject ||", "len(c.People) > 2*maxPeoplePerSubject ||")' ./internal/automation/ -run '^TestAConditionOfWaveAU6SaysWhatIsWrongWithIt$'
mutate "a page condition holds more than 10 rows" internal/automation/page_condition.go \
  's.replace("len(c.Criteria) > maxCriteriaPerPage", "len(c.Criteria) > maxCriteriaPerPage+1")' ./internal/automation/ -run '^TestAConditionOfWaveAU6SaysWhatIsWrongWithIt$'
mutate "a page condition holds with no row" internal/automation/page_condition.go \
  's.replace("return len(c.Criteria) > 0\n", "return true\n")' ./internal/automation/ -run '^TestAPageConditionWithoutRowsHoldsForNoPage$'
mutate "no label is a label that equals nothing" internal/automation/page_condition.go \
  's.replace("return (len(f.labels) == 0) == (how == CmpEquals), \"\"", "return false, \"\"")' ./internal/automation/ -run '^TestAPageWithoutLabelsHasNoneAndMatchesNoLabelComparison$'
mutate "a label that is not there denies nothing" internal/automation/page_condition.go \
  's.replace("\treturn denied, \"\"\n}", "\treturn false, \"\"\n}")' ./internal/automation/ -run '^TestAPageConditionHoldsWhenEveryRowHolds$'
mutate "a row that no longer fits its field is judged" internal/automation/page_condition.go \
  's.replace("if !ok || !slices.Contains(comparisonsOf(kind), how) {\n\t\treturn false, reasonNotComparable", "if (!ok || !slices.Contains(comparisonsOf(kind), how)) \x26\x26 false {\n\t\treturn false, reasonNotComparable")' ./internal/automation/ -run '^TestARowThatNoLongerFitsItsFieldIsNotJudged$'
mutate "the person of a test is not the actor" internal/automation/run.go \
  's.replace("ActorID: \x26c.UserID, Chain: nil", "ActorID: nil, Chain: nil")' $app -run '^TestATestStandsInThePersonWhoTestsAsTheActor$'
mutate "the facts of a run leave out the actor" internal/automation/condition_facts.go \
  's.replace("if r.context.ActorID != nil {", "if false {")' $app -run '^TestAPersonConditionJudges'
mutate "a rule started by hand has no actor" internal/automation/match.go \
  's.replace("ActorID: \x26c.UserID, Trigger: TriggerManual", "ActorID: nil, Trigger: TriggerManual")' $app -run '^TestARuleStartedByHandActsForThePersonWhoStartedIt$'
mutate "a Compare values condition is of format 1" internal/automation/format.go \
  's.replace("CondCompare: 2,", "CondCompare: 1,")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
mutate "a page condition is of format 1" internal/automation/format.go \
  's.replace("CondPage: 2,", "CondPage: 1,")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
mutate "a person condition is of format 1" internal/automation/format.go \
  's.replace("CondPerson: 2,", "CondPerson: 1,")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
mutate "a query condition is of format 1" internal/automation/format.go \
  's.replace("CondQuery: 2}", "CondQuery: 1}")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
mutate "the format of a rule ignores its conditions" internal/automation/format.go \
  's.replace("\td.walkConditions(func(c Condition) { format = max(format, conditionFormats[c.Kind]) })\n", "")' $app -run '^TestARuleOfTheNewConditionsWaitsWhileAnOlderReleaseRuns$'
mutate_web "a placeholder action is saved" src/views/rule-chain/chain-model.ts \
  's.replace("card.kind === \x27action\x27 \x26\x26 !isPlaceholder(card) ? [card.action]", "card.kind === \x27action\x27 ? [card.action]")' src/views/rule-chain/chain-model.test.ts
mutate_web "a placeholder action at the top is saved" src/views/rule-chain/chain-model.ts \
  's.replace("isInArm(card) || isPlaceholder(card)) return;", "isInArm(card)) return;")' src/views/rule-chain/chain-model.test.ts
mutate_web "a condition moves among the actions" src/views/rule-chain/chain-model.ts \
  's.replace("const rank = family(card) === \x27condition\x27 ? 1 : 2;", "const rank = 2;")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a card shows the id of what its viewer may not see" src/views/rule-chain/sentences.ts \
  's.replace("return name ?? { key: `ruleChain.unseen.${unseen}` };", "return name ?? id ?? { key: `ruleChain.unseen.${unseen}` };")' src/views/rule-chain/sentences.test.ts
# Spec 070: migrations, checkpoint signing and restore orders in the backup service.
mutate "a short backup key is taken" internal/keys/worker.go \
  's.replace("if len(secret) < minWorkerSecret {", "if len(secret) < 0 {")' ./internal/keys/ -run TestAWorkerKeyThatIsMissingOrShortIsRefused
mutate "two purposes of the backup key share a MAC key" internal/keys/worker.go \
  's.replace("w.derive(\"mac \"+purpose, sha256.Size)", "w.derive(\"mac\", sha256.Size)")' ./internal/keys/ -run TestTheWorkerKeysAreStableAndApartPerPurpose
mutate "a checkpoint key without the installation's endorsement passes" internal/audit/keychain.go \
  's.replace("\t\tif !k.endorsed(roots, sw) {\n", "\t\tif false {\n")' ./internal/audit/ -run TestAKeyWithoutTheInstallationsEndorsementFails
mutate "the installation's key still verifies after the change" internal/audit/keychain.go \
  's.replace("\t\tkey = e.public\n", "\t\t_ = e.public\n")' ./internal/audit/ -run TestTheInstallationKeySignsNothingAfterTheChange
mutate "an anchor of a stranger's key passes" internal/audit/checkpoint.go \
  's.replace("if !c.knows(a.publicKey) {", "if false {")' ./internal/audit/ -run TestAnAnchorFollowsTheKeysOfTheChain
mutate "the database takes a checkpoint of a key no longer in force" internal/db/migrations/0055_worker_keys_and_restore_codes.sql \
  's.replace("IF in_force IS NOT NULL AND in_force <> NEW.public_key THEN", "IF false THEN")' ./internal/audit/ -run TestTheInstallationKeySignsNothingAfterTheChange
mutate "a change of key leaves no record" internal/audit/keychain.go \
  's.replace("ActorID: \"backup\", Action: checkpointKeyChangedAction,", "ActorID: \"backup\", Action: \"audit.other\",")' ./internal/audit/ -run TestCheckpointsVerifyAcrossTheChangeOfKey
mutate "a change of key lands on a signed position" internal/audit/keychain.go \
  's.replace("(SELECT COALESCE(max(from_seq), 0) FROM audit_key_switch)) + 1`", "(SELECT COALESCE(max(from_seq), 0) FROM audit_key_switch)) + 0`")' ./internal/audit/ -run TestAMixedChainVerifiesAcrossTheSwitchAndTheChangeOfKey
mutate "the backup service signs every round" internal/audit/keychain.go \
  's.replace("return newest == nil || time.Since(*newest) >= every, nil", "return true, nil")' ./internal/audit/ -run TestACheckpointIsDueOnlyAfterItsInterval
mutate "a wrong code confirms a restore" internal/restore/gate.go \
  's.replace("if hmac.Equal([]byte(normaliseCode(entered)), []byte(want)) {", "if hmac.Equal([]byte(normaliseCode(entered)), []byte(want)) || true {")' $app -run TestThreeWrongCodesEndTheRestore
mutate "wrong codes are tried without end" internal/restore/gate.go \
  's.replace("if wrong >= CodeTries {", "if wrong >= CodeTries*1000 {")' $app -run TestThreeWrongCodesEndTheRestore
mutate "a code waits for ever" internal/restore/gate.go \
  's.replace("\tcase expired:\n", "\tcase false:\n")' $app -run TestARestoreWithoutItsCodeEndsAfterHalfAnHour
mutate "the console takes a code the worker never showed" internal/restore/gate.go \
  's.replace(" AND code_shown_at IS NOT NULL AND confirmation IS NULL", " AND confirmation IS NULL")' $app -run TestThreeWrongCodesEndTheRestore
mutate "an entered code reaches the audit log" internal/restore/gate.go \
  's.replace("c.Event(ActionCodeEntered, \"backup\", name, \"\", nil)", "c.Event(ActionCodeEntered, \"backup\", name+code, \"\", nil)")' $app -run TestThreeWrongCodesEndTheRestore
mutate "the seal leaves the backup out" internal/restore/gate.go \
  's.replace("return append(id[:], []byte(name)...)", "return id[:]")' $app -run TestARestoreWrittenStraightIntoTheTableIsRefused
mutate "a restore goes on without the worker's seal" internal/restore/run.go \
  's.replace("if !r.Gate.sealHolds(\"restore\", id, rs.BackupName, sealed) {", "if !r.Gate.sealHolds(\"restore\", id, rs.BackupName, sealed) \x26\x26 false {")' $app -run TestARestoreWrittenStraightIntoTheTableIsRefused
mutate "the way back restores a safety backup the worker never made" internal/restore/run.go \
  's.replace("if !r.Gate.sealHolds(\"safety\", failed.ID, failed.SafetyName, safetySeal) {", "if !r.Gate.sealHolds(\"safety\", failed.ID, failed.SafetyName, safetySeal) \x26\x26 false {")' $app -run TestARestoreWrittenStraightIntoTheTableIsRefused
mutate "a server without the owner tries to migrate" internal/config/config.go \
  's.replace("return !c.MigrateOnStart \x26\x26 c.MigrateDatabaseURL == \"\"", "return false")' ./internal/config/ -run TestOnlyAProcessWithoutTheOwnerThatDoesNotMigrateLeavesMigrations
mutate "a server that does not migrate serves an unmigrated database" internal/app/upgrade.go \
  's.replace("\t\treturn a.waitForMigrations(ctx)\n", "\t\treturn nil\n")' $app -run TestAServerWithoutTheOwnerWaitsUntilTheBackupServiceMigrated
mutate "a server without the owner runs contract migrations" internal/app/ops.go \
  's.replace("\tif a.cfg.LeavesMigrations() {\n\t\treturn 0, nil\n\t}\n", "")' $app -run TestContractMigrationsRunInTheBackupServiceAfterTheGrace
mutate "the server's checkpoint job fails once the backup service signs" internal/app/ops.go \
  's.replace("case errors.Is(err, audit.ErrKeyNotInForce):", "case errors.Is(err, audit.ErrKeyNotInForce) \x26\x26 false:")' $app -run TestTheServerStopsSigningOnceTheBackupServiceDoes
mutate "migrate in the server tries as the application role" cmd/kenwerk/worker.go \
  's.replace("\tcase cfg.LeavesMigrations():\n\t\treturn \"\", errNoOwner\n", "")' ./cmd/kenwerk/ -run TestAContainerWithoutTheOwnerSaysWhereToMigrate

# Spec 071 (wave RV4).
mutate "each IPv6 address counts apart" internal/httpapi/limiter.go \
  's.replace("addr.Prefix(ipv6NetworkBits)", "addr.Prefix(128)")' ./internal/httpapi/ -run TestAnIPv6NetworkCountsAsOneAddress
mutate "the limiter keeps windows that ended" internal/httpapi/limiter.go \
  's.replace("\tl.forgetEnded(now)\n", "")' ./internal/httpapi/ -run TestTheLimiterForgetsExpiredWindowsAsItGoes
mutate "an old window takes a new one with it" internal/httpapi/limiter.go \
  's.replace("ok \x26\x26 c.start.Equal(w.start)", "ok \x26\x26 c != nil")' ./internal/httpapi/ -run TestAResetKeyKeepsItsNewWindow
mutate "sign-ins take the room of saving" internal/httpapi/admission.go \
  's.replace("return classSignIn", "return classSave")' ./internal/httpapi/ -run 'TestSignInsCannotFillTheRoomOfSaving|TestASignInGetsInWhileSavingIsFull|TestSignInRoutesHaveTheirOwnClass'
mutate "a wait for a hash outlives its request" internal/identity/password.go \
  's.replace("case <-ctx.Done():\n\t\treturn nil, fmt.Errorf(\"identity: wait for a password hash", "case <-make(chan struct{}):\n\t\treturn nil, fmt.Errorf(\"identity: wait for a password hash")' ./internal/identity/ -run TestAWaitForAHashEndsWithItsRequest
mutate "a session that must set up a second factor reaches all of /me" internal/httpapi/server.go \
  's.replace("p.NeedsSecondFactor \x26\x26 !slices.Contains(secondFactorRoutes, r.Pattern)", "p.NeedsSecondFactor \x26\x26 !(len(r.URL.Path) >= len(\"/api/v1/me\") \x26\x26 r.URL.Path[:len(\"/api/v1/me\")] == \"/api/v1/me\") \x26\x26 !slices.Contains(secondFactorRoutes, r.Pattern)")' $app -run TestASessionThatMustSetUpASecondFactorReachesOnlyTheSetup
mutate "the sharing module trusts its caller with a guest" internal/sharing/invitations.go \
  's.replace("if err := s.perms.RequireSpace(ctx, s.pool, c.UserID, spaceID, permissions.SpaceInviteGuests); err != nil {\n\t\treturn GuestInvitation{}, err", "if false {\n\t\treturn GuestInvitation{}, nil")' $app -run 'TestTheSharingModuleRefusesAGuestToSomeoneWhoDoesNotManageTheSpace|TestAGuestInvitationCarriesOneSpace'
mutate "single sign-on makes an account from an unverified address" internal/sso/sso.go \
  's.replace("if !verified \x26\x26 !p.cfg.AllowUnverifiedEmail {", "if false \x26\x26 !verified \x26\x26 !p.cfg.AllowUnverifiedEmail {")' $app -run TestSingleSignOnMakesNoAccountFromAnAddressNobodyVerified
mutate "an operator cannot accept unverified addresses" internal/sso/sso.go \
  's.replace("if !verified \x26\x26 !p.cfg.AllowUnverifiedEmail {", "if !verified {")' $app -run TestAnOperatorMayAcceptUnverifiedAddresses
mutate "single sign-on makes accounts by default" internal/config/config.go \
  's.replace("l.boolean(\"OIDC_AUTO_CREATE\", false)", "l.boolean(\"OIDC_AUTO_CREATE\", true)")' ./internal/config/ -run TestSingleSignOnMakesNoAccountsByDefault
mutate "forgot password waits for the work of a known address" internal/httpapi/handlers_people.go \
  's.replace("\tgo func() {\n\t\tdefer func() { <-s.accountLinkWork }()", "\tfunc() {\n\t\tdefer func() { <-s.accountLinkWork }()")' $app -run TestForgotPasswordAndSignUpAnswerInTheSameTimeForAKnownAddress
mutate "a personal part goes without a recorded erasure" internal/audit/audit.go \
  's.replace("if res.ErasedParts > res.RecordedErasures {", "if false {")' ./internal/audit/ -run TestAPersonalPartRemovedWithoutARecordedErasureIsFound
mutate "a check ignores the counts of erasures" internal/audit/audit.go \
  's.replace("res.RecordedErasures += erasedCount(e.Details)\n", "")' ./internal/audit/ -run TestAnErasureRecordedWithItsCountKeepsTheCheckWhole
mutate "anonymising records no count" internal/identity/lifecycle.go \
  's.replace("audit.DetailErasedParts: erased}", "\"erased\": erased}")' $app -run TestPersonalDataInTheAuditLogCanBeErasedWhileTheChainHolds
mutate "a permission change is counted at every statement" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("IF current_setting(\x27kenwerk.permissions_counted\x27, true) = \x27yes\x27 THEN", "IF false THEN")' ./internal/permissions/ -run TestALongPermissionChangeDoesNotHoldUpOthers
mutate "a group change holds the count until it commits" internal/db/migrations/0057_counted_at_commit.sql \
  's.replace("ON group_members\n    DEFERRABLE INITIALLY DEFERRED", "ON group_members\n    DEFERRABLE INITIALLY IMMEDIATE")' ./internal/permissions/ -run TestALongPermissionChangeDoesNotHoldUpOthers
mutate "an export cut at its limit says it is complete" internal/audit/audit.go \
  's.replace("case n >= maxRows:\n\t\tend = CSVLimited", "case false:\n\t\tend = CSVLimited")' ./internal/audit/ -run TestAnExportCutAtItsLimitSaysSo
mutate "the pages of an export overlap" internal/audit/audit.go \
  's.replace("AND e.seq > $11", "AND e.seq >= $11")' ./internal/audit/ -run TestAnExportEndsWithTheCountOfItsEvents
mutate "the console check of the audit log has the limit of a read" internal/httpapi/handlers.go \
  's.replace("s.deps.CheckAudit(db.WithQueryLimit(r.Context(), auditWalkLimit))", "s.deps.CheckAudit(db.WithQueryLimit(r.Context(), queryLimit))")' ./internal/httpapi/ -run TestTheConsoleCheckOfTheAuditLogIsNotCutAtTheLimitOfARead
mutate_collab "the editing service takes any bearer as the API" access.mjs \
  's.replace("return timingSafeEqual(digest(authorization), digest(`Bearer ${token}`));", "return authorization.startsWith(\"Bearer \");")' access.test.mjs
mutate_collab "an unset token lets the API in" access.mjs \
  's.replace("if (!token || typeof authorization", "if (typeof authorization")' access.test.mjs
# Spec 072: the module boundary, the owner's password, and slow work one at a time.
mutate "a module names another module's table" internal/labels/labels.go \
  's + "\nconst crossing = `SELECT id FROM users`\n"' ./internal/db/ -run TestModulesNameOnlyTheirOwnTablesOrListedOnes
mutate "the boundary check counts the SQL of tests" internal/db/boundary_test.go \
  's.replace(" || strings.HasSuffix(path, \"_test.go\") {\n\t\t\t\treturn err", " {\n\t\t\t\treturn err")' ./internal/db/ -run TestCountCrossingsCountsOnlyOtherModulesOutsideTests
mutate "a view of the migrations has no owner to check" internal/db/boundary_test.go \
  's.replace("\t\tfor _, match := range createdView.FindAllStringSubmatch(code, -1) {\n\t\t\tout[tableKey(match[1])] = true\n\t\t}\n", "")' ./internal/db/ -run TestEveryTableHasAnOwningModule
mutate "the owner's password stays in the address on psql's command line" cmd/kenwerk/restore.go \
  's.replace("\tu.User = neturl.User(u.User.Username())\n", "")' ./cmd/kenwerk/ -run TestTheOwnersPasswordIsTakenOutOfTheAddress
mutate "a failed backup can be restored" internal/backups/readiness.go \
  's.replace("WHERE name = $1 AND ok)", "WHERE name = $1)")' ./internal/backups/ -run TestReadinessSaysWhetherABackupIsWholeAndWhetherOneIsOpen
mutate "a node that left still holds up a restore" internal/restore/restore.go \
  's.replace("\"DELETE FROM ops.nodes WHERE node_id = $1\"", "\"SELECT $1::uuid\"")' ./internal/restore/ -run TestALeavingNodeNoLongerCountsAsBusy
mutate "a stored choice of another module is not read" internal/settings/settings.go \
  's.replace("\treturn json.Unmarshal(raw, v)\n}\n\n// LoadEach", "\treturn nil\n}\n\n// LoadEach")' ./internal/settings/ -run TestLoadFillsAStoredValueAndLeavesAMissingOneAlone
mutate_collab "every recheck runs at once, beside the one in flight" access.mjs \
  's.replace("    if (!running) {\n", "    if (true) {\n")' access.test.mjs
mutate_collab "rechecks asked for during a run are dropped" access.mjs \
  's.replace("    return queued;\n", "    return running;\n")' access.test.mjs
# Spec 073 (wave PB1): draft and published spaces.
pub=./internal/publishing/
docpkg=./internal/document/
mutate "the managed rule lets an administrator edit" internal/permissions/evaluate.go \
  's.replace("check(LayerSpace, RuleManaged, in.Space.PairRole != PairPublished, false)", "check(LayerSpace, RuleManaged, in.Space.PairRole != PairPublished || holds(in, SpaceAdminister), false)")' $perms -run 'TestMatrixEvaluate$'
mutate "SQL: the editing list ignores the managed rule" internal/db/migrations/0078_credential_limits.sql \
  's.replace("      AND s.pair_role IS DISTINCT FROM \x27published\x27\n", "")' $perms -run 'TestMatrixSQLAgreesWithEvaluate$'
mutate "a refusal in a published space does not say why" internal/permissions/service.go \
  's.replace("} else if refusedOnlyAsManaged(d) {", "} else if false \x26\x26 refusedOnlyAsManaged(d) {")' $app -run '^TestNobodyWritesAPublishedSpaceByHand$'
mutate "the trigger is dropped" internal/db/migrations/0061_publishing.sql \
  's.replace("IF space IS NOT NULL AND current_setting(\x27kenwerk.release\x27, true)", "IF false AND space IS NOT NULL AND current_setting(\x27kenwerk.release\x27, true)")' $app -run '^TestTheDatabaseRefusesAWriteIntoAPublishedSpaceWithoutTheReleaseMark$'
mutate "the end of a pair reaches no node" internal/db/migrations/0061_publishing.sql \
  's.replace("UPDATE OF status, pair_role ON spaces", "UPDATE OF status ON spaces")' $app -run '^TestTurningThePartOffKeepsPublishedSpacesReadOnlyAndEndingOpen$'
mutate "the migration gives administrators no release" internal/db/migrations/0061_publishing.sql \
  's.replace("SELECT rbac_split_roles_from(\x27space.administer\x27, ARRAY[\x27space.release\x27]);", "SELECT 1;")' $perms -run 'TestBuiltInRolesMatchTheTemplates$'
mutate "out of step ignores the look" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("IF p.look IS DISTINCT FROM pp.released_look THEN", "IF false THEN")' $app -run '^TestOutOfStepFollowsEachAspectAndComesBackWhenUndone$'
mutate "a draft space builds a public site" internal/permissions/evaluate.go \
  's.replace("check(LayerSpace, ruleDraftNotPublic, in.Space.PairRole != PairDraft, false)", "check(LayerSpace, ruleDraftNotPublic, true, false)")' $perms -run 'TestMatrixEvaluate$'
mutate "a linked draft space keeps its site" internal/sites/rule.go \
  's.replace("if space.PairRole == permissions.PairDraft {\n\t\treturn s.withdraw(ctx, system(), v)", "if space.PairRole == permissions.PairDraft \x26\x26 false {\n\t\treturn s.withdraw(ctx, system(), v)")' $app -run '^TestLinkingTakesTheSiteAndLinksOfTheDraftSpaceDown$'
mutate "a public link of a draft space stays" internal/sites/rule.go \
  's.replace("\t\tAND sp.pair_role IS DISTINCT FROM \x27draft\x27\n", "")' $app -run '^TestLinkingTakesTheSiteAndLinksOfTheDraftSpaceDown$'
mutate "a release copies a comment" internal/publishing/release.go \
  's.replace("attachments.SourcesForRelease(ctx, q, shownFiles(src, rd.version)); err != nil {", "attachments.SourcesForRelease(ctx, q, s.everyFileOf(ctx, src, rd.version)); err != nil {").replace("fileSteps(p.Draft, shownFiles(src, pl.version), rd.files,", "fileSteps(p.Draft, sourceIDs(rd.files), rd.files,").replace("// shownFiles are the files a released version shows", "func (s *Service) everyFileOf(ctx context.Context, src pages.ReleaseSource, v pages.ReleasedVersion) []uuid.UUID {\n\tshown := shownFiles(src, v)\n\tif all, err := s.attachments.ListForPage(ctx, src.ID); err == nil {\n\t\tfor _, a := range all {\n\t\t\tshown = append(shown, a.ID)\n\t\t}\n\t}\n\treturn shown\n}\n\nfunc sourceIDs(m map[uuid.UUID]attachments.ReleaseSource) []uuid.UUID {\n\tvar out []uuid.UUID\n\tfor id := range m {\n\t\tout = append(out, id)\n\t}\n\treturn out\n}\n\n// shownFiles are the files a released version shows")' $app -run '^TestFilesAreCopiedOnlyWhenTheyChangedAndReadersGetTheCopy$'
mutate "a link keeps the draft id" internal/publishing/rewrite.go \
  's.replace("\t\tr.linkMap[id.String()] = twin.String()\n\t\treturn twin, toTwin", "\t\tr.linkMap[id.String()] = twin.String()\n\t\treturn id, toTwin")' $pub -run 'TestALinkToAReleasedPageNamesItsTwinAndKeepsItsHeading$'
mutate "a file route serves the draft file" internal/publishing/rewrite.go \
  's.replace("n.Attrs[document.FileAttribute] = copied.String()", "n.Attrs[document.FileAttribute] = map[bool]string{true: s}[copied != uuid.Nil]")' $app -run '^TestFilesAreCopiedOnlyWhenTheyChangedAndReadersGetTheCopy$'
mutate "a twin version keeps the draft summary" internal/publishing/release.go \
  's.replace("Summary: w.note, Silent: w.silent, Run: w.bulk}", "Summary: pl.version.Summary, Silent: w.silent, Run: w.bulk}")' $app -run '^TestReleasingOnePageMakesATwinReadersSee$'
mutate "a run takes the newest version instead of the previewed one" internal/publishing/release.go \
  's.replace("pl, err := s.planPage(ctx, tx, p, src, number)", "pl, err := s.planPage(ctx, tx, p, src, src.CurrentVersion+0*number)")' $app -run '^TestARunTakesThePreviewedVersionAndRefusesAnOldPreview$'
mutate "a preview older than an hour is taken" internal/publishing/release.go \
  's.replace("\tif !fresh {\n", "\tif false \x26\x26 !fresh {\n")' $app -run '^TestARunTakesThePreviewedVersionAndRefusesAnOldPreview$'
mutate "a release needs no view of the published space" internal/publishing/release.go \
  's.replace("permissions.SpaceView); err != nil || !d.Allowed {", "permissions.SpaceView); err != nil || (!d.Allowed \x26\x26 false) {")' $app -run '^TestAReleaseNeedsEachOfItsRights$'
mutate "a release needs no space.release" internal/publishing/release.go \
  's.replaceAll("permissions.SpaceRelease); err != nil {", "permissions.SpaceView); err != nil {")' $app -run '^TestAReleaseNeedsEachOfItsRights$'
mutate "an unchanged release makes a version" internal/publishing/release.go \
  's.replace("\treturn aspects, actionNone\n}", "\treturn aspects, actionChange\n}")' $app -run '^TestReleasingOnePageMakesATwinReadersSee$'
mutate "an unchanged file is copied again" internal/publishing/release.go \
  's.replace("{ return f.copy == nil || f.copied != f.version }", "{ return true }")' $app -run '^TestFilesAreCopiedOnlyWhenTheyChangedAndReadersGetTheCopy$'
mutate "a file removed in the draft stays on the twin" internal/publishing/release.go \
  's.replace("if err := s.attachments.TrashForRelease(ctx, tx, c, copied); err != nil {", "if err := func() error { _ = copied; return nil }(); err != nil {")' $app -run '^TestFilesAreCopiedOnlyWhenTheyChangedAndReadersGetTheCopy$'
mutate "a reader of the draft space sees its release status" internal/publishing/release.go \
  's.replace("if err != nil || (!edits \x26\x26 !releases) {", "if err != nil || (!edits \x26\x26 !releases \x26\x26 false) {")' $app -run '^TestAReaderOfThePublishedSpaceNeverReachesTheDraft$'
mutate "a twin names its draft to every reader" internal/publishing/release.go \
  's.replace("\tif seen {\n\t\tout.DraftPageID = \x26draft", "\tif seen || true {\n\t\tout.DraftPageID = \x26draft")' $app -run '^TestAReaderOfThePublishedSpaceNeverReachesTheDraft$'
mutate "the published space names its draft space to every reader" internal/publishing/pair.go \
  's.replace("\t\tif seen {\n\t\t\tsp, err := spaces.LoadIn(ctx, s.pool, side.id)", "\t\tif seen || true {\n\t\t\tsp, err := spaces.LoadIn(ctx, s.pool, side.id)")' $app -run '^TestAReaderOfThePublishedSpaceNeverReachesTheDraft$'
mutate "a chain of pairs is allowed" internal/publishing/pair.go \
  's.replace("\tif published.PairRole == permissions.PairDraft {\n", "\tif false {\n")' $app -run '^TestAPairIsRefusedWhereItWouldBreakTheModel$'
mutate "a space with content becomes a published space" internal/publishing/pair.go \
  's.replace("\tif len(found) == 0 {\n\t\treturn nil\n\t}", "\tif true {\n\t\treturn nil\n\t}")' $app -run '^TestAPairIsRefusedWhereItWouldBreakTheModel$'
mutate "the publishing routes are served while the part is off" internal/httpapi/handlers_publishing.go \
  's.replace("\t\treturn s.experimental(features.ExperimentalPublishing, next)\n", "\t\t_ = features.ExperimentalPublishing\n\t\treturn next\n")' $app -run '^TestEveryPublishingRouteIsOffUntilTurnedOnExceptEndingAPair$'
mutate "ending a pair closes while the part is off" internal/httpapi/handlers_publishing.go \
  's.replace("Object(permissions.SpaceAdminister), s.handlePublishingEnd)", "Object(permissions.SpaceAdminister), on(s.handlePublishingEnd))")' $app -run '^TestEveryPublishingRouteIsOffUntilTurnedOnExceptEndingAPair$'
mutate "a block reference is left out of the list a release rewrites" internal/document/references.go \
  's.replace("\tTypePageCard: \"page_id\",\n", "")' $docpkg -run 'TestEveryAttributeThatHoldsAnIDIsListed$'
# Spec 076: a change that lets more through is a system administrator's, confirmed.
mutate "an administrator keeps fewer backups" internal/backups/schedule.go \
  's.replace("if !change.Confirmed \x26\x26 keepsFewer(next, stored, w) {", "if false {")' $app -run 'TestKeepingFewerBackupsNeedsASystemAdministrator|TestKeepingFewerBackupsNeedsAFreshLoginAndASecondFactor'
mutate "a change before any worker checked in counts as more" internal/backups/schedule.go \
  's.replace("return fewerKept || lessOften", "return (fewerKept || lessOften) \x26\x26 false")' $app -run TestKeepingFewerBackupsNeedsASystemAdministrator
mutate "a confirmed change of fewer backups is not asked of the worker" internal/backups/schedule.go \
  's.replace("if !change.Confirmed || !belowHeld(next, w) {", "if true {")' $app -run TestTheRightWorkerCodeKeepsFewerBackups
mutate "the console takes a code for fewer backups the worker never showed" internal/backups/schedule.go \
  's.replace(" AND code_shown_at IS NOT NULL AND confirmation IS NULL", " AND confirmation IS NULL")' $app -run TestKeepingFewerBackupsNeedsTheWorkerCode
mutate "an entered code for fewer backups reaches the audit log" internal/backups/schedule.go \
  's.replace("c.Event(ActionScheduleCodeEntered, \"backup\", id.String(), \"\", nil)", "c.Event(ActionScheduleCodeEntered, \"backup\", id.String()+code, \"\", nil)")' $app -run TestTheRightWorkerCodeKeepsFewerBackups
mutate "the worker keeps fewer backups at once" internal/backups/held.go \
  's.replace("\tif keep >= h.Keep {\n", "\tif keep >= 0 {\n")' $app -run TestTheWorkerKeepsItsBackupsWhateverTheDatabaseSays
mutate "the worker backs up less often at once" internal/backups/held.go \
  's.replace("seconds <= h.IntervalSeconds {", "seconds >= 0 {")' $app -run TestTheWorkerKeepsItsBackupsWhateverTheDatabaseSays
mutate "a fresh worker keeps fewer than its defaults" internal/backups/held.go \
  's.replace("h.Keep = max(keep, d.Keep)", "h.Keep = keep")' ./internal/backups/ -run TestAWorkerThatHoldsNothingYetKeepsTheMore
mutate "a damaged file of the worker is a fresh start" internal/backups/held.go \
  's.replace("return Held{}, fmt.Errorf(\"backups: %s is damaged: %v\", path, err)", "return Held{path: path}, nil")' ./internal/backups/ -run TestADamagedHeldFileIsNeverAFreshStart
mutate "a wrong code lowers what the worker holds to" internal/backups/held.go \
  's.replace("codes.Matches(scheduleCodePurpose, ch.message(), *req.confirmation):", "(codes.Matches(scheduleCodePurpose, ch.message(), *req.confirmation) || true):")' $app -run TestKeepingFewerBackupsNeedsTheWorkerCode
mutate "wrong codes for fewer backups are tried without end" internal/backups/held.go \
  's.replace("if ch.Wrong >= ConfirmationTries {", "if ch.Wrong >= ConfirmationTries*1000 {")' $app -run TestKeepingFewerBackupsNeedsTheWorkerCode
mutate "a code for fewer backups waits for ever" internal/backups/held.go \
  's.replace("case time.Since(ch.ShownAt) > ConfirmationLifetime:", "case false:")' $app -run TestACodeForFewerBackupsEndsAfterHalfAnHour
mutate "every code for fewer backups has the same random part" internal/backups/held.go \
  's.replace("out := append([]byte{}, c.Nonce...)", "out := []byte{}")' ./internal/backups/ -run TestTheCodeOfAChallengeCoversTheAskAndTheValues
mutate "a code for fewer backups leaves the ask out" internal/backups/held.go \
  's.replace("\tout = append(out, c.Request[:]...)\n", "")' ./internal/backups/ -run TestTheCodeOfAChallengeCoversTheAskAndTheValues
mutate "the worker answers an ask for other values than the section" internal/backups/held.go \
  's.replace("if req == nil || req.keep != b.Keep || req.intervalHours != b.IntervalHours {", "if req == nil {")' $app -run TestTheWorkerKeepsItsBackupsWhateverTheDatabaseSays
mutate "a worker without its key shows a code" internal/backups/held.go \
  's.replace("\tif !codes.HoldsKey() {\n", "\tif false {\n")' $app -run TestAWorkerWithoutItsKeyKeepsItsBackups
mutate "the console never learns what the worker holds to" internal/backups/held.go \
  's.replace("SET held_keep = $1, held_interval = $2 WHERE id = 1", "SET held_keep = $1, held_interval = $2 WHERE id = 0")' $app -run TestTheRightWorkerCodeKeepsFewerBackups
mutate "an administrator weakens the rule for logging in" internal/settings/guard.go \
  's.replace("if a.looserThan(*stored.(*Access)) \x26\x26 !c.Confirmed {", "if false {")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "a weaker second factor counts as stricter" internal/settings/guard.go \
  's.replace("if slices.Index(secondFactorStrength, a.SecondFactor) < slices.Index(secondFactorStrength, stored.SecondFactor) {", "if false {")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "a longer idle time counts as stricter" internal/settings/guard.go \
  's.replace("if stored.IdleMinutes != 0 \x26\x26 (a.IdleMinutes == 0 || a.IdleMinutes > stored.IdleMinutes) {", "if false {")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "guests again count as stricter" internal/settings/guard.go \
  's.replace("if a.GuestInvites \x26\x26 !stored.GuestInvites {", "if false {")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "a new domain for signing up counts as stricter" internal/settings/guard.go \
  's.replace("\t\tif !slices.ContainsFunc(stored.SignupDomains,", "\t\tif false \x26\x26 !slices.ContainsFunc(stored.SignupDomains,")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "an administrator shortens the audit retention" internal/settings/guard.go \
  's.replace("\tif !c.Confirmed {\n\t\treturn nil, ConfirmationRequired(\"Keeping audit rows", "\tif false {\n\t\treturn nil, ConfirmationRequired(\"Keeping audit rows")' $app -run TestAShorterAuditRetentionNeedsAConfirmedChangeAndAReason
mutate "a shorter retention needs no reason" internal/settings/guard.go \
  's.replace("if reason == \"\" ||", "if false ||")' $app -run TestAShorterAuditRetentionNeedsAConfirmedChangeAndAReason
mutate "a shorter retention holds at once" internal/settings/guard.go \
  's.replace("From: c.At.Add(RetentionLoweringDelay)}", "From: c.At}")' $app -run TestAShorterAuditRetentionNeedsAConfirmedChangeAndAReason
mutate "a form sets a shorter retention itself" internal/settings/guard.go \
  's.replace("\t\tr.Lowering = inForce.Lowering\n", "")' $app -run TestAShorterAuditRetentionNeedsAConfirmedChangeAndAReason
mutate "the prune command takes a shorter retention before its time" internal/settings/guard.go \
  's.replace("if r.Lowering == nil || at.Before(r.Lowering.From) {", "if r.Lowering == nil {")' $app -run TestAShorterAuditRetentionNeedsAConfirmedChangeAndAReason
mutate "the console forms start from the defaults" internal/settings/sections.go \
  's.replace("\tif err := s.ReadSection(ctx, name, v); err != nil {\n\t\treturn nil, err\n\t}\n\tif look, ok", "\tif err := s.Read(ctx, name, v); err != nil {\n\t\treturn nil, err\n\t}\n\tif look, ok")' $app -run TestAWeakerRuleForLoggingInNeedsAConfirmedChange
mutate "a confirmed change takes no second factor" internal/httpapi/handlers_console.go \
  's.replace("\tif !s.confirmSecondFactor(w, r, in.Code) {\n\t\treturn\n\t}\n\tc := s.caller(r)", "\tc := s.caller(r)")' $app -run 'TestKeepingFewerBackupsNeedsAFreshLoginAndASecondFactor|TestAWeakerRuleForLoggingInNeedsAConfirmedChange'
mutate "a confirmed change needs no system administrator" internal/httpapi/handlers_console.go \
  's.replace("Sensitive(Permission(identity.PermSystemAdministrator)),\n\t\ts.handleSectionSetConfirmed", "Sensitive(admin),\n\t\ts.handleSectionSetConfirmed")' $app -run 'TestKeepingFewerBackupsNeedsASystemAdministrator|TestAWeakerRuleForLoggingInNeedsAConfirmedChange'
mutate "a confirmed change needs no fresh login" internal/httpapi/handlers_console.go \
  's.replace("Sensitive(Permission(identity.PermSystemAdministrator)),\n\t\ts.handleSectionSetConfirmed", "SessionOnly(Permission(identity.PermSystemAdministrator)),\n\t\ts.handleSectionSetConfirmed")' $app -run 'TestKeepingFewerBackupsNeedsAFreshLoginAndASecondFactor|TestAWeakerRuleForLoggingInNeedsAConfirmedChange'
mutate "codes for a confirmed change are tried without end" internal/httpapi/handlers_installation.go \
  's.replace("if code != \"\" \x26\x26 !s.loginByAcc.allow(", "if false \x26\x26 !s.loginByAcc.allow(")' $app -run TestWrongCodesForAConfirmedChangeAreLimited
mutate "the backup section is stored past its module" internal/httpapi/handlers_console.go \
  's.replace("if section := r.PathValue(\"section\"); section == settings.SectionBackups {", "if section := r.PathValue(\"section\"); section == \"\" {")' $app -run TestKeepingFewerBackupsNeedsASystemAdministrator
mutate "an administrator takes back a restore" internal/httpapi/handlers_running.go \
  's.replace("\"DELETE /api/v1/admin/backups/restore\", system,", "\"DELETE /api/v1/admin/backups/restore\", admin,")' $app -run TestOnlyASystemAdministratorTakesBackARestore
mutate "an administrator enters the code for fewer backups" internal/httpapi/handlers_running.go \
  's.replace("\"POST /api/v1/admin/backups/schedule/code\", system,", "\"POST /api/v1/admin/backups/schedule/code\", admin,")' $app -run TestKeepingFewerBackupsNeedsTheWorkerCode
mutate "a restore cannot be confirmed during maintenance" internal/httpapi/middleware.go \
  's.replace("\t\"/api/v1/admin/backups/restore/code\", BackchannelLogoutPath,\n", "\tBackchannelLogoutPath,\n")' $app -run TestTheRestoreCodeIsTakenDuringMaintenance
# Spec 073 (wave PB2): the whole space, leaving out, taking off, batches and the release screen.
mutate "a left-out page goes in a whole-space run" internal/publishing/runs.go \
  's.replace("\tcase r.LeftOut:\n", "\tcase false \x26\x26 r.LeftOut:\n")' $pub -run 'TestEachPageOfAScopeGetsItsPartInARun$'
mutate "a restricted draft page goes in a bulk run unnamed" internal/publishing/runs.go \
  's.replace("\tcase r.Restricted \x26\x26 !r.released()", "\tcase false \x26\x26 r.Restricted \x26\x26 !r.released()")' $pub -run 'TestEachPageOfAScopeGetsItsPartInARun$'
mutate "a page below a page left out goes" internal/publishing/runs.go \
  's.replace("\tcase r.ParentID != nil \x26\x26 skippedAbove[*r.ParentID]:", "\tcase false \x26\x26 r.ParentID != nil \x26\x26 skippedAbove[*r.ParentID]:")' $pub -run 'TestEachPageOfAScopeGetsItsPartInARun$'
mutate "an archived draft page leaves its twin as it is" internal/publishing/runs.go \
  's.replace("\t\t\treturn decision{action: actionArchive, reason: \"archived\"}", "\t\t\treturn decision{action: actionNone}")' $pub -run 'TestEachPageOfAScopeGetsItsPartInARun$'
mutate "a deleted draft page leaves its twin to readers" internal/publishing/runs.go \
  's.replace("\t\t\treturn decision{action: actionTakeOff, reason: \"deleted\"}", "\t\t\treturn decision{action: actionNone}")' $pub -run 'TestEachPageOfAScopeGetsItsPartInARun$'
mutate "a released twin goes to the end of its siblings" internal/publishing/runexec.go \
  's.replace("\t\t\tat = slices.Index(order, inDraftOrder[i-1]) + 1", "\t\t\tat = len(order)")' $pub -run 'TestATwinTakesItsPlaceAfterTheSiblingBeforeItsDraftPage$'
mutate "a run past the limit is one transaction" internal/publishing/limits.go \
  's.replace("\tn := l.batchPages(w)\n\treturn (w.pages + n - 1) / n", "\treturn 0")' $pub -run 'TestARunThatWouldTakeLongGoesInBatches$'
mutate "take-off purges" internal/pages/release_bulk.go \
  's.replace("UPDATE pages SET pre_trash_status = status, status = \x27trashed\x27, trash_item_id = $2, updated_at = now()\n\t\t\tWHERE id IN (SELECT descendant_id FROM page_tree WHERE ancestor_id = $1) AND status <> \x27trashed\x27", "DELETE FROM pages WHERE id IN (SELECT descendant_id FROM page_tree WHERE ancestor_id = $1) AND $2::uuid IS NOT NULL")' $app -run '^TestTakingOffSendsTwinsToTheTrashAndNeverPurges$'
mutate "a batch commits half" internal/publishing/runsets.go \
  's.replace("\tif err := s.flushSet(ctx, tx, c, b); err != nil {\n\t\treturn err\n\t}\n\treturn b.writeOutcomes(ctx, tx)", "\tpending := b.pending\n\tif sp, err := tx.Begin(ctx); err == nil {\n\t\tif s.flushSet(ctx, sp, c, b) == nil {\n\t\t\t_ = sp.Commit(ctx)\n\t\t} else {\n\t\t\t_ = sp.Rollback(ctx)\n\t\t\tfor _, p := range pending {\n\t\t\t\tb.failed[p.pl.src.ID] = true\n\t\t\t\tb.skipped = append(b.skipped, skippedPage{draft: p.pl.src.ID, reason: skipFileMissing})\n\t\t\t}\n\t\t}\n\t}\n\treturn b.writeOutcomes(ctx, tx)")' $app -run '^TestABatchedRunStopsInsideABatchAndResumesWithTheSameVersions$'
mutate "a run ignores lost rights" internal/publishing/runexec.go \
  's.replace("\tif err := s.runRights(ctx, tx, r.actor, st.pair); err != nil {", "\tif err := s.runRights(ctx, tx, r.actor, st.pair); false \x26\x26 err != nil {")' $app -run '^TestARunStopsWhenItsReleaserLosesTheRightAndCanBeCancelled$'
mutate "a single release goes while a larger run goes" internal/publishing/runs.go \
  's.replace("\tif going {\n\t\treturn errRunGoing()", "\tif false \x26\x26 going {\n\t\treturn errRunGoing()")' $app -run '^TestARunStopsWhenItsReleaserLosesTheRightAndCanBeCancelled$'
mutate "watchers get one notification per page" internal/notify/fanout.go \
  's.replace("\tif p.ReleaseRunID != nil {\n", "\tif false \x26\x26 p.ReleaseRunID != nil {\n")' $app -run '^TestARunIsOneFeedItemAndOneNotificationPerPerson$'
mutate "a silent run tells watchers" internal/notify/releases.go \
  's.replace("\tif p.Silent || p.Outcome != \"done\"", "\tif p.Outcome != \"done\"")' $app -run '^TestARunIsOneFeedItemAndOneNotificationPerPerson$'
mutate "the feed shows one item per page" internal/feed/feed.go \
  's.replace("\t\t  AND NOT ` + byRun(\"v\") + `\n", "\n")' $app -run '^TestARunIsOneFeedItemAndOneNotificationPerPerson$'
mutate "a released task list makes task rows" internal/pages/pages.go \
  's.replace("\tif in.version.Released {\n", "\tif false \x26\x26 in.version.Released {\n")' $app -run '^TestARunIsOneFeedItemAndOneNotificationPerPerson$'
mutate "the consistency check reports nothing" internal/publishing/check.go \
  's.replace("\tout.Found = append(out.Found, items...)", "\tout.Found = append(out.Found, items[:0]...)")' $app -run '^TestTheConsistencyCheckFindsAndFixesWhatDrifted$'
mutate "the consistency check fixes what it only looks at" internal/publishing/check.go \
  's.replace("\t\tif !fix {\n\t\t\treturn errCheckOnly\n\t\t}", "\t\tif false {\n\t\t\treturn errCheckOnly\n\t\t}")' $app -run '^TestTheConsistencyCheckFindsAndFixesWhatDrifted$'
mutate "a sibling of a moved page is marked" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("IF dprev IS DISTINCT FROM tprev AND dnext IS DISTINCT FROM tnext THEN", "IF dprev IS DISTINCT FROM tprev OR dnext IS DISTINCT FROM tnext THEN")' $app -run '^TestSiblingsAreOrderedAsInTheDraftAndOnlyAMovedPageIsMarked$'
mutate "a waiting link marks nothing" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("        aspects := aspects || \x27links\x27::text;\n", "")' $app -run '^TestLinksInOneRunResolveBothWaysAndWaitingLinksMarkTheirPage$'
mutate "a new version of a file marks nothing" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("        aspects := aspects || \x27files\x27::text;\n", "")' $app -run '^TestANewVersionOfAFileMarksItsPageAndItsReleaseCopiesIt$'
mutate "a page moved away keeps its pair" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("    DELETE FROM page_pairs WHERE draft_page_id = OLD.id;\n    RETURN NULL;", "    RETURN NULL;")' $app -run '^TestRemovalsInTheDraftAreMirroredByAWholeSpaceRelease$'
mutate "deleting a space of a pair keeps the pair" internal/db/migrations/0064_release_exclusions.sql \
  's.replace("    UPDATE space_pairs SET ended_at = now() WHERE id = sp.id;\n", "")' $app -run '^TestEndingRelinkingAndDeletingSpacesOfAPair$'
mutate "the export needs no audit right" internal/publishing/export.go \
  's.replace("permissions.SpaceAudit); err != nil {", "permissions.SpaceView); err != nil {")' $app -run '^TestEveryReleaseRouteAsksForItsRight$'
mutate "the release routes are served while the part is off" internal/httpapi/handlers_releases.go \
  's.replace("\t\treturn s.experimental(features.ExperimentalPublishing, next)\n", "\t\t_ = features.ExperimentalPublishing\n\t\treturn next\n")' $app -run '^TestEveryReleaseRouteAsksForItsRight$'
mutate "a page hidden from the releaser goes in a bulk run" internal/publishing/runs.go \
  's.replace("\t\tif !r.Visible {\n", "\t\tif false \x26\x26 !r.Visible {\n")' $app -run '^TestRestrictedDraftPagesStayOutOfBulkRunsUnlessNamed$'
mutate "the home page of the draft names the draft space to readers" internal/publishing/release.go \
  's.replace("\t\treturn pl.published.Name\n", "\t\treturn pl.version.Title\n")' $app -run '^TestAReaderOfThePublishedSpaceNeverReachesTheDraftAfterABulkRun$'
# Spec 073 (wave PB3): approval releases, withdrawal and verification.
mutate "a release takes the head version of a controlled page" internal/publishing/runs.go \
  's.replace("\t\treturn *c.approved\n", "\t\treturn c.head\n")' $pub -run '^TestAReleaseTakesTheApprovedVersionOfAControlledPage$'
mutate "withdrawal leaves the twin" internal/publishing/approval.go \
  's.replace("\t\treturn s.takeOffWithdrawn(ctx, e)\n", "\t\treturn nil\n")' $app -run '^TestWithdrawalTakesTheTwinOffAtOnce$'
mutate "an approval release runs with the approver's rights instead of the release path" internal/publishing/runexec.go \
  's.replace("\tif r.system() {\n\t\treturn nil\n\t}\n\tif err := s.runRights(", "\tif r.system() \x26\x26 r.causedBy != nil {\n\t\tr.actor = *r.causedBy\n\t}\n\tif err := s.runRights(")' $app -run '^TestApprovalReleasesTheApprovedVersionThroughTheReleasePath$'
mutate "verification ignores the link mapping" internal/publishing/verify.go \
  's.replace("\t\t\tin.twins[id] = to\n", "\t\t\t_ = to\n")' $pub -run '^TestTheRewriteIsDoneAgainFromItsLinkMapAlone$'
mutate "the release mark is set without running the space" internal/pages/workflows.go \
  's.replace("\tif !workflow.ReleaseMarksDiffer(before, after) {", "\tif true {")' $app -run '^TestTheMarkIsSetByWhoeverRunsTheSpaceAndIgnoredOutsideAPair$'
mutate "a state of another kind releases when approved" internal/workflow/workflow.go \
  's.replace("\t\tif s.ReleaseWhenApproved \x26\x26 s.Kind != KindApproved {", "\t\tif false {")' ./internal/workflow/ -run '^TestOnlyAnApprovedStateReleasesWhenApproved$'
mutate "a run takes controlled pages under only approval releases" internal/publishing/runs.go \
  's.replace("\tcase r.Control != nil \x26\x26 rules.approvalOnly:", "\tcase false \x26\x26 r.Control != nil \x26\x26 rules.approvalOnly:")' $pub -run '^TestControlledPagesAreLeftToApprovalWhenThePairAsks$'
mutate "a person releases a controlled page by hand under only approval releases" internal/publishing/release.go \
  's.replace("\tif !p.Settings.OnlyApprovalReleases {\n\t\treturn nil", "\tif true {\n\t\treturn nil")' $app -run '^TestOnlyApprovalReleasesControlledPages$'
mutate "a version in review is not Waiting for approval" internal/publishing/release.go \
  's.replace("\tif out.Status == StatusReleased \x26\x26 ctl.head > src.CurrentVersion {", "\tif false {")' $app -run '^TestApprovalReleasesTheApprovedVersionThroughTheReleasePath$'
mutate "returning to the approved text releases again" internal/publishing/approval.go \
  's.replace(" || a.released == a.version || a.inStep {", " || a.released == a.version {")' $app -run '^TestApprovalReleasesTheApprovedVersionThroughTheReleasePath$'
mutate "readers see the approver without the setting" internal/publishing/release.go \
  's.replace("\tif settings.ShowApprovers {\n", "\tif true {\n")' $app -run '^TestAReaderOfThePublishedSpaceNeverReachesTheDraftAfterAnApprovalRelease$'
mutate "an approval release tells nobody" internal/notify/releases.go \
  's.replace("\tif p.CausedBy == nil || p.DraftPageID == uuid.Nil {", "\tif true {")' $app -run '^TestAReviewThatPassesReleasesAndTellsTheApproverAndTheAuthors$'
mutate "approval releases a page restricted in the draft" internal/publishing/runexec.go \
  's.replace("\tcase g.restricted[src.ID]:\n", "\tcase false \x26\x26 g.restricted[src.ID]:\n")' $app -run '^TestAnApprovalReleaseLeavesARestrictedPageToAPerson$'
mutate "a release copies a file as it is now instead of as the approved version pinned it" internal/publishing/release.go \
  's.replace("\t\t\tstep.version, step.pin = pin.Version, \x26pin\n", "\t\t\t_ = pin\n")' $app -run '^TestAReleaseOfTheApprovedVersionCopiesTheFileItPinned$'
mutate "a failed approval release says nothing on its page" internal/publishing/release.go \
  's.replace("\tout.ApprovalRelease = \x26a\n", "\t_ = a\n")' $app -run '^TestAFailingApprovalReleaseLeavesThePageApproved$'
# Wave PF2g (spec 122, M5): a run writes its pages set by set, makes its twins in batches and
# hands over to a fresh job. The form that writes one page at a time is the rule the
# equivalence tests compare with.
pf2g_same='^TestASetBasedRunWritesWhatAPageByPageRunWrote$'
mutate "a run writes every page alone" internal/publishing/runexec.go \
  's.replace("\tif !s.limits.PageByPage {", "\tif s.limits.PageByPage {")' $app -run '^TestARunOfManyPagesSendsFewQueriesAPage$'
mutate "a page brought back from the archive goes in the set" internal/publishing/runsets.go \
  's.replace(" \x26\x26 (pl.existing != nil || pl.made != nil) \x26\x26 !pl.unarchive", " \x26\x26 (pl.existing != nil || pl.made != nil)")' $app -run "$pf2g_same"
mutate "a page pair keeps the changes it had before the release" internal/publishing/runsets.go \
  's.replace("\t\t\tchanged = \x27{}\x27, changed_since = NULL`,", "\t\t\tchanged_since = NULL`,")' $app -run "$pf2g_same"
mutate "a moved page is written in the set and keeps its old parent" internal/pages/release_write.go \
  's.replace(" || twice || !sameParent(p.ParentID, w.Parent) || ", " || twice || ")' $app -run "$pf2g_same"
mutate "twins made together share a place" internal/pages/release_sets.go \
  's.replace("\t\t\tnext[key] = pos + 1\n", "\t\t\tnext[key] = pos\n")' $app -run '^(TestASetBasedRunWritesWhatAPageByPageRunWrote|TestASetThatFailsLeavesWhatAPageByPageBatchLeft)$'
mutate "a page written alone in a run commits half" internal/publishing/runexec.go \
  's.replace("\tq := tx\n\tif slices.ContainsFunc(pl.files, fileStep.needed) {", "\tq := tx\n\tif true {").replace("\tif errors.Is(err, storage.ErrNotFound) {\n\t\tfailed[in.src.ID] = true", "\tif err != nil || errors.Is(err, storage.ErrNotFound) {\n\t\tfailed[in.src.ID] = true")' $app -run '^TestASetThatFailsLeavesWhatAPageByPageBatchLeft$'
pf2g_aside='^TestAFreshJobStepsAsideFromARunItNoLongerHolds$'
mutate "a fresh job carries on a run that is no longer running" internal/publishing/runhandover.go \
  's.replace("if r.status != \"running\" || in.HandedAt == nil", "if in.HandedAt == nil")' $app -run "$pf2g_aside"
mutate "a fresh job carries on without the heartbeat it was handed" internal/publishing/runhandover.go \
  's.replace(" || in.HandedAt == nil || in.HandedOver == nil", " || in.HandedOver == nil")' $app -run "$pf2g_aside"
mutate "a fresh job carries on without the moment of the hand-over" internal/publishing/runhandover.go \
  's.replace(" || in.HandedOver == nil || heartbeat == nil", " || heartbeat == nil")' $app -run "$pf2g_aside"
mutate "a fresh job carries on a run with no heartbeat" internal/publishing/runhandover.go \
  's.replace(" || heartbeat == nil || !heartbeat.Equal(*in.HandedAt) {", " || !heartbeat.Equal(*in.HandedAt) {")' $app -run "$pf2g_aside"
mutate "a fresh job carries on a run that was resumed while it waited" internal/publishing/runhandover.go \
  's.replace(" || heartbeat == nil || !heartbeat.Equal(*in.HandedAt) {", " || heartbeat == nil {")' $app -run '^(TestAHandOverThatWaitedWhileItsRunWasResumedStepsAside|TestAFreshJobStepsAsideFromARunItNoLongerHolds)$'
mutate "a fresh job carries on after a release of the pair came and went" internal/publishing/runhandover.go \
  's.replace(" OR started_at > $4 OR heartbeat_at > $4))", " OR heartbeat_at > $4))")' $app -run '^TestAHandedOverRunStopsWhenAReleaseCameAndWentWhileItsJobWaited$'
mutate "a fresh job carries on after another run of the pair went" internal/publishing/runhandover.go \
  's.replace(" OR started_at > $4 OR heartbeat_at > $4))", " OR started_at > $4))")' $app -run '^TestAHandedOverRunStopsWhenAnotherRunOfItsPairWentWhileItsJobWaited$'
mutate "a handed-over run loses its turn while its fresh job waits" internal/publishing/runhandover.go \
  's.replace("heartbeat_at = now() + $2::float8 * interval", "heartbeat_at = now() + 0 * $2::float8 * interval")' $app -run '^TestAHandedOverRunKeepsItsTurnWhileItsFreshJobWaits$'
mutate "a handed-over run whose job has not begun waits for it to be cancelled or resumed" internal/publishing/runview.go \
  's.replace("\n\t\t\t\tOR heartbeat_at > clock_timestamp())", ")")' $app -run '^TestAHandedOverRunWhoseJobHasNotBegunCanBe'
mutate "a job runs past its deadline" internal/publishing/runhandover.go \
  's.replace("time.Until(t.deadline) <= deadlineMargin", "time.Until(t.deadline) <= 0")' $pub -run '^TestAJobHandsOverBeforeItsDeadline$'
mutate "a twin made in a set is audited without its parent" internal/pages/release_sets.go \
  's.replace("map[string]any{\"parent_id\": t.Parent, \"kind\": made[t.ID].Kind}", "map[string]any{\"kind\": made[t.ID].Kind}")' $app -run "$pf2g_same"
mutate "a set keeps no links" internal/pages/release_write.go \
  's.replace("\tif err := syncLinksMany(ctx, tx, set); err != nil {", "\tif err := syncLinksMany(ctx, tx, set[:0]); err != nil {")' $app -run "$pf2g_same"
mutate "a set keeps no mentions" internal/pages/release_write.go \
  's.replace("\tmentions, err := syncMentionsMany(ctx, tx, set)\n", "\tmentions, err := syncMentionsMany(ctx, tx, set[:0])\n")' $app -run "$pf2g_same"
mutate "a run never hands over" internal/publishing/runhandover.go \
  's.replace("\treturn t.after > 0 \x26\x26 time.Since(t.started) >= t.after", "\treturn false")' $app -run '^TestALongRunHandsOverToFreshJobsAndEndsAsOneRun$'
mutate "a handed-over run goes beside another run of its pair" internal/publishing/runhandover.go \
  's.replace("\t\tif other {\n", "\t\tif false \x26\x26 other {\n")' $app -run '^TestAHandedOverRunThatFindsAnotherRunOfItsPairGoingStops$'
mutate "taking twins off asks the pool for a second connection" internal/pages/release_bulk.go \
  's.replace("s.settings.TrashRetentionIn(ctx, tx)", "s.settings.TrashRetention(ctx)")' $app -run '^TestARunNeverWaitsForASecondConnection$'
mutate "trashing a copy asks the pool for a second connection" internal/attachments/released.go \
  's.replace("s.settings.TrashRetentionIn(ctx, tx)", "s.settings.TrashRetention(ctx)")' $app -run '^TestARunNeverWaitsForASecondConnection$'
mutate "a run marks no page whose waiting link it gave a twin" internal/publishing/runexec.go \
  's.replace("AND rp.outcome = \x27released\x27 AND rp.action = $3)`,", "AND rp.outcome = \x27released\x27 AND rp.action = $3 AND false)`,")' $app -run '^TestARunThatGivesAWaitingLinkATwinMarksThePageThatHoldsIt$'
mutate "a run of 1,000 pages may hold its transaction for 30 seconds" internal/publishing/limits.go \
  's.replace("TransactionBudget: 5 * time.Second", "TransactionBudget: 30 * time.Second")' $pub -run '^TestARunThatWouldTakeLongGoesInBatches$'
pf2g_twins='^TestWritingTwinsAsASetWritesWhatWritingThemOneByOneWrote$'
mutate "a write with no version goes in the set" internal/pages/release_write.go \
  's.replace("\treturn w.Version == nil || twice || ", "\treturn twice || ")' $app -run "$pf2g_twins"
mutate "a twin named twice goes in the set" internal/pages/release_write.go \
  's.replace("\treturn w.Version == nil || twice || ", "\treturn w.Version == nil || ")' $app -run "$pf2g_twins"
mutate "a controlled twin goes in the set" internal/pages/release_write.go \
  's.replace(" || controlled || p.Kind == KindTemplate", " || p.Kind == KindTemplate")' $app -run "$pf2g_twins"
mutate "a template goes in the set" internal/pages/release_write.go \
  's.replace(" || controlled || p.Kind == KindTemplate", " || controlled")' $app -run "$pf2g_twins"
mutate "an exempt label is written with the set" internal/pages/release_write.go \
  's.replace("\t\t\tset[i].alone = true\n", "\t\t\t_ = i\n")' $app -run "$pf2g_twins"
mutate "the writes before one that goes alone land after it" internal/pages/release_write.go \
  's.replace("\t\tif err := s.writeTwinsTogether(ctx, tx, c, together, written); err != nil {\n\t\t\treturn nil, err\n\t\t}\n\t\ttogether = nil\n", "")' $app -run "$pf2g_twins"
mutate "a later page of a batch misses the twin a page made alone" internal/publishing/runsets.go \
  's.replace("\t\tb.runTwins[a.in.src.ID] = (*b.out)[len(*b.out)-1].twin", "\t\t_ = (*b.out)[len(*b.out)-1].twin")' $app -run '^TestAPageThatMakesItsTwinAloneIsSeenByThePagesAfterItInItsBatch$'
mutate "a batch takes BatchSize pages whatever they take" internal/publishing/runexec.go \
  's.replace("\tif r.batchPages > 0 {", "\tif false {")' $app -run '^TestABatchHoldsNoMorePagesThanFitInTheBudget$'
mutate "a batch takes as many pages as files it copies take time" internal/publishing/limits.go \
  's.replace("\treturn max(1, min(l.BatchSize, int(l.TransactionBudget/perPage)))", "\treturn l.BatchSize")' $pub -run '^TestARunThatWouldTakeLongGoesInBatches$'
mutate "a page that goes alone is priced as a page of a set" internal/publishing/limits.go \
  's.replace("time.Duration(w.alone)*l.PerPage", "time.Duration(w.alone)*l.RunPerPage")' $pub -run '^TestARunThatWouldTakeLongGoesInBatches$'
mutate "a page that moves is priced as a page of a set" internal/publishing/runs.go \
  's.replace("\treturn slices.Contains(d.aspects, aspectPlace) || ", "\treturn ")' $pub -run '^TestAPageThatGoesAloneIsPricedAsOne$'
mutate "a page back from the archive is priced as a page of a set" internal/publishing/runs.go \
  's.replace("aspectPlace) || r.TwinArchived\n", "aspectPlace)\n")' $pub -run '^TestAPageThatGoesAloneIsPricedAsOne$'
mutate "a page with no new version is priced as a page of a set" internal/publishing/runs.go \
  's.replace("\t\tcase actionUpdate:\n\t\t\tn++\n", "")' $pub -run '^TestAPageThatGoesAloneIsPricedAsOne$'
# Spec 073 (wave PB4): a draft space started from a space with content, the space-wide
# verification, the weekly check and what PB2 and PB3 left for it.
mutate "the draft space receives a view-only grant" internal/permissions/start.go \
  's.replace("\t\tif !slices.ContainsFunc(perms, ", "\t\tif false \x26\x26 !slices.ContainsFunc(perms, ")' $app -run '^TestAReaderOfTheOldSpaceNeverReachesTheDraftsAfterAStart$'
mutate "a copy loses the restriction of its page" internal/pages/start_copy.go \
  's.replace("\tif err := copyRestrictions(ctx, tx, src.ID, target.ID); err != nil {", "\tif err := error(nil); err != nil {")' $app -run '^TestAReaderOfTheOldSpaceNeverReachesTheDraftsAfterAStart$'
mutate "a page is paired out of step after the start" internal/publishing/start.go \
  's.replace("written.Title, made.ParentID,", "written.Title, src.ParentID,")' $app -run '^TestAStartPairsEveryPageInStepAndItsLinksLeadToTheCopies$'
mutate "a start refused by the database" internal/db/migrations/0072_draft_space_from_existing.sql \
  's.replace("\x27take_off\x27, \x27start\x27", "\x27take_off\x27")' $app -run '^TestAStartPairsEveryPageInStepAndItsLinksLeadToTheCopies$'
mutate "a copy links to the published pages" internal/publishing/start_rewrite.go \
  's.replace("\tto, ok := r.m.pages[id]\n", "\tto, ok := id, false\n")' $pub -run '^TestAStartLeadsEveryReferenceToTheCopiesAndTakesNothingAway$'
mutate "a start is undone after a release" internal/publishing/start.go \
  's.replace("\t\tif !ok {\n\t\t\treturn apperr.Conflict(\"released_since_start\"", "\t\tif false \x26\x26 !ok {\n\t\t\treturn apperr.Conflict(\"released_since_start\"")' $app -run '^TestAStartIsUndoneUntilTheFirstRelease$'
mutate "the start routes are served while the part is off" internal/httpapi/handlers_publishing.go \
  's.replace("on(s.handlePublishingStart))", "s.handlePublishingStart)")' $app -run '^TestEveryPublishingRouteIsOffUntilTurnedOnExceptEndingAPair$'
mutate "verification finds every twin the same" internal/publishing/verify.go \
  's.replace("\tif hash == want {\n", "\tif hash == want || true {\n")' $app -run '^TestTheSpaceWideVerificationReportsEachOutcome$'
mutate "a purged draft is counted as verified" internal/publishing/verify_space.go \
  's.replace("\t\tout.Counts[VerifyDraftPurged]++\n", "\t\tout.Counts[VerifyOK]++\n")' $app -run '^TestTheSpaceWideVerificationReportsEachOutcome$'
mutate "the weekly check runs every hour" internal/publishing/selfcheck.go \
  's.replace("\tif ran \x26\x26 last.At.After(since) \x26\x26 time.Since(last.At) < SelfCheckEvery {", "\tif ran \x26\x26 last.At.After(since) \x26\x26 false {")' $app -run '^TestTurningThePartOffAndOnAgainKeepsThePairsAndChecksThemOnce$'
mutate "turning the part on again runs no check" internal/features/experimental.go \
  's.replace("\t\tif !kept {\n\t\t\tat = time.Now().UTC()", "\t\tif false \x26\x26 !kept {\n\t\t\tat = time.Now().UTC()")' $app -run '^TestTurningThePartOffAndOnAgainKeepsThePairsAndChecksThemOnce$'
mutate "the health page hides what the check found" internal/health/health.go \
  's.replace("\tcase f.PublishingFound > 0:\n", "\tcase false:\n")' ./internal/health/ -run '^TestTheCheckOfDraftAndPublishedSpacesWarnsOfWhatItFoundAndOfItsAge$'
mutate "a writer sees what each release became" internal/publishing/release.go \
  's.replace("\tif releases {\n\t\tif out.ReleasedAs, err", "\tif true {\n\t\tif out.ReleasedAs, err")' $app -run '^TestADraftPagesHistoryNamesWhatEachReleaseBecame$'
mutate "a reader is told why Edit is missing" internal/publishing/release.go \
  's.replace("\tout.WouldEdit = !d.Allowed \x26\x26 permissions.RefusedOnlyAsManaged(d)", "\tout.WouldEdit = !d.Allowed")' $app -run '^TestATwinTellsWouldBeEditorsWhyEditIsMissing$'
mutate "the tree lists pages in step as changed" internal/publishing/tree.go \
  's.replace("released_version > 0 AND cardinality(changed) > 0", "released_version > 0")' $app -run '^TestTheTreeOfADraftSpaceListsThePagesChangedSinceTheirRelease$'
mutate "a reader of the draft space sees what changed" internal/publishing/tree.go \
  's.replace("\tif err != nil || (!edits \x26\x26 !releases) {", "\tif err != nil || (false \x26\x26 !edits \x26\x26 !releases) {")' $app -run '^TestTheTreeOfADraftSpaceListsThePagesChangedSinceTheirRelease$'
mutate "the person who deleted a space is told" internal/notify/releases.go \
  's.replace("func(person uuid.UUID) bool { return person == p.ActorID })", "func(person uuid.UUID) bool { return false })")' $app -run '^TestDeletingASpaceOfAPairTellsTheOtherSidesAdministrators$'
mutate "a space event names no actor" internal/spaces/spaces.go \
  's.replace("map[string]any{\"space_id\": s.ID, \"actor_id\": c.UserID}", "map[string]any{\"space_id\": s.ID}")' $app -run '^TestDeletingASpaceOfAPairTellsTheOtherSidesAdministrators$'
mutate "a bundle drops the left-out marks" internal/exchange/bundlein.go \
  's.replace("\treturn in.s.leftOut.Write(ctx, tx, here, in.c.UserID)\n", "\treturn nil\n")' $app -run '^TestABundleOfADraftSpaceCarriesItsLeftOutMarksAndNotThePair$'
mutate "a stopped approval release is not on the release screen" internal/publishing/screen.go \
  's.replace("(scope <> \x27page\x27 OR actor_type <> $2)", "(scope <> \x27page\x27 AND actor_type <> $2)")' $app -run '^TestAStoppedApprovalReleaseIsResumedFromTheReleaseScreen$'
mutate "a file of a twin carries no control block" internal/exchange/export.go \
  's.replace("\t\tif p.Control == nil \x26\x26 s.twinControl != nil {", "\t\tif false \x26\x26 p.Control == nil \x26\x26 s.twinControl != nil {")' $app -run '^TestAnExportOfATwinCarriesTheControlBlockOfItsApproval$'
mutate "a start copies an archived page" internal/publishing/start.go \
  's.replace("p.Status == \"published\" \x26\x26 p.ArchivedAt == nil \x26\x26", "p.Status == \"published\" \x26\x26")' $pub -run '^TestAStartCopiesParentsFirstAndCountsWhatStays$'
# Spec 080, wave SR1: a total counts only what can be shown, the way back to a result and the
# filter below a page never reveal a hidden page, and the marks and ways forward of the screen.
mutate "a controlled page the reader may not see counts in a search" internal/search/words.go \
  's.replace("out.Total = min(len(visible), totalLimit)", "out.Total = min(len(p.ids), totalLimit)")' $app -run '^TestASearchCountsOnlyPagesTheReaderMaySee$'
mutate "the way back to a result names a hidden page" internal/search/search.go \
  's.replace("\t\tif !hidden[c.crumb.ID] {", "\t\tif !hidden[c.crumb.ID] || len(hidden) >= 0 {")' $app -run '^TestSearchBreadcrumbsNameOnlyPagesTheReaderMaySee$'
mutate "the way back marks no ancestor for the rule" internal/search/search.go \
  's.replace("AND (pc.approved_version IS NULL OR pc.state_kind = \x27obsolete\x27))", "AND false)")' $app -run '^TestSearchBreadcrumbsNameOnlyPagesTheReaderMaySee$'
mutate "a page names a hidden page in its way back" internal/pages/pages.go \
  's.replace("\t\tif !slices.Contains(hidden, b.crumb.ID) {", "\t\tif !slices.Contains(hidden, b.crumb.ID) || len(hidden) >= 0 {")' $app -run '^TestSearchBreadcrumbsNameOnlyPagesTheReaderMaySee$'
mutate "a spelling suggestion spells the filters" internal/search/search.go \
  's.replace("\t\tcase m == nil:\n", "\t\tcase m == nil || true:\n")' ./internal/search/ -run '^TestWordsToSpellLeaveTheFiltersOutAndKeepATitle$'
mutate "a hidden page narrows a search to its branch" internal/search/search.go \
  's.replace("err != nil || hidden {", "err != nil || (false \x26\x26 hidden) {")' $app -run '^TestSearchBelowAPageTheReaderMayNotSeeFindsNothing$'
mutate "a result does not say it is a home page" internal/search/words.go \
  's.replace("s.home_page_id IS NOT DISTINCT FROM p.id,", "false,")' $app -run '^TestSearchResultsSayWhichPageIsAHomePage$'
mutate_web "an empty result offers to remove filters that are not there" src/views/search.tsx \
  's.replace("if (narrowed \x26\x26 words.text.trim() !== \x27\x27) {", "if (words.text.trim() !== \x27\x27) {")' src/views/search.test.ts
mutate_web "the home page is marked as a page" src/components/kind-mark.tsx \
  's.replace("if (item.home) return \x27home\x27;", "")' src/components/kind-mark.test.ts
mutate_web "a file in the box has no mark of its kind" src/components/quick-search.tsx \
  's.replace("mark: { type: \x27file\x27 as const, filename: f.filename },", "mark: NO_MARK,")' src/components/reading.test.ts

# Spec 086, wave SR2: a task follows the rule of its page, people are found by the start of a
# word and only where the reader may see them, and the marks of the other tabs.
mutate "a task on a page the reader may not see is found" internal/search/search.go \
  's.replace("JOIN perm_visible_pages($1, $6) v ON v.page_id = t.page_id", "JOIN pages v ON v.id = t.page_id AND $1::uuid IS NOT NULL AND ($6::uuid[] IS NULL OR true)")' $app -run '^TestTaskSearchFollowsThePageOfTheTask$'
mutate "a task on an archived page is found" internal/search/search.go \
  's.replace("AND ($4::boolean OR (s.status = \x27active\x27 AND p.archived_at IS NULL))", "AND ($4::boolean OR true)")' $app -run '^TestTaskSearchFollowsThePageOfTheTask$'
mutate "a guest is offered people outside the space" internal/sharing/sharing.go \
  's.replace("\tif mayBrowse {", "\tif mayBrowse || len(text) >= 0 {")' $app -run '^TestFieldsWithoutViewProfilesOfferOnlyPeopleOfTheSpace$'
mutate "the box offers people without view profiles" internal/identity/users.go \
  's.replace("WHERE perm_has_global($3, $4)", "WHERE true OR perm_has_global($3, $4)")' $app -run '^TestFieldsWithoutViewProfilesOfferOnlyPeopleOfTheSpace$'
mutate "the People tab lists people out of reach" internal/people/people.go \
  's.replace("JOIN perm_visible_people($1) v ON v.user_id = u.id", "JOIN users v ON v.id = u.id AND $1::uuid IS NOT NULL")' $app -run '^TestThePeopleTabKeepsToWhomTheReaderMaySee$'
mutate "a field finds a part inside an address" internal/identity/names.go \
  's.replace("return escaped + \"%\"", "return \"%\" + escaped + \"%\"")' $app -run '^TestPeopleFieldsFindTheStartOfAnyWordOfAName$'
mutate "a field finds only whole words" internal/identity/names.go \
  's.replace("terms[i] = \"\x27\" + w + \"\x27:*\"", "terms[i] = \"\x27\" + w + \"\x27\"")' ./internal/identity/ -run '^TestNameWordsAreStartsOfWords$'
mutate_web "the Tasks tab asks for the filters of pages" src/views/search.tsx \
  's.replace("for (const key of [\x27q\x27, \x27space_id\x27, \x27archived\x27]) {", "for (const key of [...address.keys()]) {")' src/views/search.test.ts
# Spec 087, wave SR3: search reads the words a reader sees, and the pass that brings old entries
# up to date reads the version readers see, creates no entry, waits for older releases and is
# through only when it reaches the last entry. Only the text pass tests run the pass.
mutate "search leaves out the caption of a table" internal/document/document.go \
  's.replace("\tTypeTable:           {line: []string{\"caption\"}},\n", "")' ./internal/document/ -run '^(TestTextHoldsTheWordsAReaderSeesInCaptionsTitlesAndButtons|TestEveryTextAttributeIsSearchedOrNamedAsNotRead)$'
mutate "the text pass fills the readers' entry from the working version" internal/pages/search_text.go \
  's.replace("JOIN page_versions v ON v.page_id = p.id AND v.number = p.current_version", "JOIN page_versions v ON v.page_id = p.id AND v.number = GREATEST(p.current_version, COALESCE((SELECT c.head_version FROM page_control c WHERE c.page_id = p.id), 0))")' $app -run '^TestTheTextPass'
mutate "the text pass creates an entry readers match" internal/search/text_pass.go \
  's.replace("SELECT page_id FROM search_documents WHERE page_id > $1 ORDER BY page_id LIMIT $2", "SELECT id FROM pages WHERE id > $1 ORDER BY id LIMIT $2").replace(/UPDATE search_documents d[\s\S]*?IS DISTINCT FROM n\.body/, "INSERT INTO search_documents (page_id, title, body) SELECT n.page_id, \x27\x27, n.body FROM unnest($1::uuid[], $2::text[]) AS n(page_id, body) ON CONFLICT (page_id) DO UPDATE SET body = EXCLUDED.body")' $app -run '^TestTheTextPass'
mutate "the text pass brings back a working entry that was dropped" internal/search/text_pass.go \
  's.replace(/UPDATE search_working d[\s\S]*?IS DISTINCT FROM n\.body/, "INSERT INTO search_working (page_id, title, body) SELECT n.page_id, \x27\x27, n.body FROM unnest($1::uuid[], $2::text[]) AS n(page_id, body) ON CONFLICT (page_id) DO UPDATE SET body = EXCLUDED.body")' $app -run '^TestTheTextPass'
mutate "the text pass runs beside an older release" internal/app/search_text.go \
  's.replace("older, err := a.olderReleaseRuns(ctx)", "older, err := false, error(nil)")' $app -run '^TestTheTextPass'
mutate "the text pass is through when a run stops at its budget" internal/app/search_text.go \
  's.replace("a.log.Info(\"search text pass paused\", \"stopped_after\", cursor)\n\t\t\treturn nil", "return a.finishTextPass(ctx)")' $app -run '^TestTheTextPass'
mutate_web "the kind filter offers Database while databases are off" src/components/search-filters.ts \
  's.replace("kind !== \x27database\x27 || capabilities.databases", "true")' src/components/search-filters.test.ts
# Spec 090, wave RV11: a settings change records each changed field before and after, keeps
# the values of unlisted fields, names and passwords out, the appearance answer is kept per
# node and limited per address, and a link keeps no title.
mutate "a field not listed as safe keeps its values in the audit row" internal/settings/changes.go \
  's.replace("\t\tif !slices.Contains(safe, name) {", "\t\tif false \x26\x26 !slices.Contains(safe, name) {")' $settings
mutate "the organisation name keeps its values in the audit row" internal/settings/changes.go \
  's.replace("\"banner_ends\", \"welcome_page\"},", "\"banner_ends\", \"welcome_page\", \"organisation_name\"},")' $settings
mutate "a long value is kept whole in the audit row" internal/settings/changes.go \
  's.replace("\tif utf8.RuneCountInString(s) <= maxAuditValueRunes {", "\tif true || utf8.RuneCountInString(s) <= maxAuditValueRunes {")' $settings
mutate "an address keeps its user and password in the audit row" internal/settings/changes.go \
  's.replace("\tu.User = nil\n", "")' $settings
mutate "a terms or help address may carry a user and password" internal/settings/sections.go \
  's.replace(" \x26\x26 u.User == nil \x26\x26", " \x26\x26")' $settings
mutate "a section change records nothing before" internal/settings/sections.go \
  's.replace("changes, err := SectionChanges(name, stored, v)", "changes, err := SectionChanges(name, v, v)")' $app -run '^(TestASettingsChangeRecordsEachChangedFieldBeforeAndAfter|TestTheOrganisationNameIsRecordedAsChangedWithoutItsValue)$'
mutate "a reset of the look records nothing" internal/settings/sections.go \
  's.replace("SectionChanges(SectionLook, stored, \x26Look{})", "SectionChanges(SectionLook, \x26Look{}, \x26Look{}); _ = stored")' $app -run '^TestAResetOfTheLookRecordsWhatItReset$'
mutate "a stored value records no change" internal/settings/settings.go \
  's.replace("changes, err := Changes(before, raw, safe)", "changes, err := Changes(raw, raw, safe)")' $app -run '^TestAStoredSettingRecordsItsValueBeforeAndAfter$'
mutate "the general values record no change" internal/settings/settings.go \
  's.replace("Changes(before, stored, valuesSafeFields)", "Changes(stored, stored, valuesSafeFields); _ = before")' $app -run '^TestTheGeneralValuesRecordWhatChanged$'
mutate "the backup schedule records no change" internal/backups/schedule.go \
  's.replace("settings.SectionChanges(settings.SectionBackups, stored, next)", "settings.SectionChanges(settings.SectionBackups, next, next)")' $app -run '^TestTheBackupScheduleRecordsWhatChanged$'
mutate "the appearance is read again on every call" internal/settings/appearance.go \
  's.replace("\tif !s.appearance.readAt.IsZero() \x26\x26", "\tif false \x26\x26 !s.appearance.readAt.IsZero() \x26\x26")' $app -run '^TestTheAppearanceAnswerIsKeptUntilASettingChanges$'
mutate "a section change leaves the old appearance" internal/settings/sections.go \
  's.replace("\tif err == nil {\n\t\ts.forgetAppearance()\n\t}\n\treturn v, err\n", "\treturn v, err\n")' $app -run '^TestTheAppearanceAnswerIsKeptUntilASettingChanges$'
mutate "a reset of the look leaves the old appearance" internal/settings/sections.go \
  's.replace("\tif err == nil {\n\t\ts.forgetAppearance()\n\t}\n\treturn err\n}\n\n// AuditDays", "\treturn err\n}\n\n// AuditDays")' $app -run '^TestTheAppearanceAnswerIsKeptUntilASettingChanges$'
mutate "the appearance answer has no limit per address" internal/httpapi/handlers_appearance.go \
  's.replace("if PrincipalFrom(r.Context()) == nil \x26\x26 !s.appearanceCalls.allow(", "if false \x26\x26 !s.appearanceCalls.allow(")' $app -run '^TestTheAppearanceAnswerIsLimitedPerAddressWithoutALogin$'
mutate "a saved link keeps its title" internal/document/attrs.go \
  's.replace("\treturn Mark{Type: MarkLink, Attrs: map[string]any{\"href\": address.KeyFree(safe)}}, nil", "\tattrs := map[string]any{\"href\": address.KeyFree(safe)}\n\tkeepText(m.Attrs, attrs, \"title\", 1000)\n\treturn Mark{Type: MarkLink, Attrs: attrs}, nil")' ./internal/document/
# Spec 081, wave SC4: the administration answers only the sections of its registry, hides a
# section whose experimental part is off, and its jump field finds nothing of a hidden section.
mutate_web "an unknown address opens a section of the administration" src/views/admin-sections.ts \
  's.replace("return ADMIN_SECTIONS.find((section) => section.id === id);", "return ADMIN_SECTIONS.find((section) => section.id === id) ?? ADMIN_SECTIONS[0];")' src/views/admin-sections.test.ts
mutate_web "a section whose experimental part is off stays in the sidebar" src/views/admin-sections.ts \
  's.replace("!section.experimental || capabilities[section.experimental]", "true")' src/views/admin-sections.test.ts
mutate_web "the jump field finds settings of a section that is not shown" src/views/admin-search.ts \
  's.replace("...SETTINGS_INDEX.filter((entry) => ids.has(entry.tab)),", "...SETTINGS_INDEX,")' src/views/admin-search.test.ts
mutate_web "a section sits in two groups" src/views/admin-sections.ts \
  's.replace("{ id: \x27webhooks\x27, group: \x27admin-data\x27, width: \x27column\x27, doc: ADMIN_GUIDE },", "{ id: \x27webhooks\x27, group: \x27admin-data\x27, width: \x27column\x27, doc: ADMIN_GUIDE },\n  { id: \x27webhooks\x27, group: \x27tools\x27, width: \x27column\x27, icon: IconList, doc: ADMIN_GUIDE },")' src/views/admin-sections.test.ts
# Spec 094: the key of a space in addresses, and what a person without access sees.
mutate "a space set to stay hidden answers no access" internal/spaces/access.go \
  's.replace("\tswitch answer {\n\tcase AnswerNoAccess:", "\tswitch AnswerNoAccess {\n\tcase AnswerNoAccess:")' $app -run '^(TestASpaceThatStaysHiddenAnswersEveryRefusalAlike|TestASpaceSetToStayHiddenStillAnswersNotFound)$'
mutate "the no-access answer names the page" internal/httpapi/handlers_content.go \
  's.replace("\ts.fail(w, r, s.deps.Sharing.Refusal(r.Context(), id, err))", "\tif refusal, ok := apperr.As(s.deps.Sharing.Refusal(r.Context(), id, err)); ok \x26\x26 refusal.Kind == apperr.KindForbidden {\n\t\twriteError(w, http.StatusForbidden, refusal.Code, id.String())\n\t\treturn\n\t}\n\ts.fail(w, r, err)")' $app -run '^TestNoAccessSaysSoAndNothingMore$'
mutate "the draft space of a pair takes the setting" internal/spaces/access.go \
  's.replace("\t\tif sp.PairRole == permissions.PairDraft {\n\t\t\treturn apperr.Conflict(", "\t\tif false {\n\t\t\treturn apperr.Conflict(")' $app -run '^TestTheDraftSpaceOfAPairStaysHidden$'
mutate "the draft space of a pair answers what it holds" internal/spaces/access.go \
  's.replace("status == StatusTrashed || system || pairRole == permissions.PairDraft", "status == StatusTrashed || system")' $app -run '^TestTheDraftSpaceOfAPairStaysHidden$'
mutate "anyone who sees a space sets its access answer" internal/spaces/access.go \
  's.replace("\t\tsp, err := s.requireAdmin(ctx, tx, c, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif !slices.Contains(answers", "\t\tsp, err := load(ctx, tx, id)\n\t\tif err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif !slices.Contains(answers")' $app -run '^TestTheAccessAnswerIsASettingOfItsAdministrators$'
mutate "every reader of a space reads its access answer" internal/spaces/spaces.go \
  's.replace("\tif sp.Can[permissions.SpaceAdminister] {\n\t\tif err := s.fillAccessAnswer", "\tif sp.Can != nil {\n\t\tif err := s.fillAccessAnswer")' $app -run '^TestTheAccessAnswerIsASettingOfItsAdministrators$'
mutate "a saved link keeps the key of its space" internal/document/attrs.go \
  's.replace("Attrs: map[string]any{\"href\": address.KeyFree(safe)}}, nil", "Attrs: map[string]any{\"href\": safe}}, nil")' ./internal/document/ -run '^TestASavedLinkToAPageHoldsNoKey$'
mutate "a request from the no-access screen skips the space owners" internal/sharing/sharing.go \
  's.replace("\tif kind == kindView {\n\t\tif people, err = spaces.OwnerIDsIn(", "\tif len(kind) < 0 {\n\t\tif people, err = spaces.OwnerIDsIn(")' $app -run '^TestARequestFromTheNoAccessScreenAsksTheSpaceOwnersFirst$'
mutate "one person opens any number of view requests" internal/sharing/sharing.go \
  's.replace("\tif open >= maxOpenViewRequests {", "\tif open < 0 {")' $app -run '^TestOnePersonHasAtMostTwentyOpenViewRequests$'
mutate "an old key of the draft space reaches readers" internal/publishing/rewrite.go \
  's.replace("\treturn slices.ContainsFunc(s.OldKeys,", "\treturn false \x26\x26 slices.ContainsFunc(s.OldKeys,")' ./internal/publishing/ -run '^TestCanonicalAddressesAndOldKeysOfTheDraftSpaceAreRewritten$'
mutate "a release keeps a draft id in a canonical address" internal/publishing/rewrite.go \
  's.replace("var pageHref = regexp.MustCompile(`^(?:/spaces/[^/?#]+)?/pages/", "var pageHref = regexp.MustCompile(`^/pages/")' ./internal/publishing/ -run '^TestCanonicalAddressesAndOldKeysOfTheDraftSpaceAreRewritten$'
mutate "one key is one space's old key and another's current key" internal/db/migrations/0076_space_access_answer.sql \
  's.replace("RAISE EXCEPTION \x27this key is held by another space\x27 USING ERRCODE = \x27unique_violation\x27;", "NULL;")' $app -run '^TestOneKeyBelongsToOneSpaceInEitherTable$'
# Spec 084, wave SC6: the list of one's own sessions shows only sessions that still work.
mutate "the sessions list shows sessions past their absolute limit" internal/identity/users.go \
  's.replace("WHERE user_id = $1 AND expires_at > $2 AND last_seen_at", "WHERE user_id = $1 AND last_seen_at")' ./internal/identity/ -run '^TestSessionsLeaveOutSessionsPastTheirLimits$'
mutate "the sessions list shows sessions past their idle limit" internal/identity/users.go \
  's.replace(" AND last_seen_at > $2 - make_interval(secs => $3)\n", " AND $3::float8 IS NOT NULL\n")' ./internal/identity/ -run '^TestSessionsLeaveOutSessionsPastTheirLimits$'
mutate_web "the bar offers tabs while a second factor is required" src/views/account-sections.ts \
  's.replace("return needsSecondFactor ? [] : accountTabs();", "return accountTabs();")' src/views/account-sections.test.ts
# Spec 089, wave HF1: the installation's header and footer hold text and links only, links that
# cannot hide where they go, small limits; only an administrator with a fresh login changes them,
# the change is audited with what it was before, and readers are answered from a copy per node.
mutate "a header or footer may link over plain http" internal/document/header_footer.go \
  's.replace("\tcase \"https\":\n\t\treturn isPlainHTTPS(u)", "\tcase \"https\", \"http\":\n\t\treturn isPlainHTTPS(u)")' $docpkg
mutate "a header or footer link may carry a user part" internal/document/header_footer.go \
  's.replace("return u.User == nil \x26\x26 u.Opaque", "return u.Opaque")' $docpkg
mutate "a header or footer link may name a host in look-alike letters" internal/document/header_footer.go \
  's.replace("asciiHost.MatchString(u.Hostname()) \x26\x26 ", "")' $docpkg
mutate "a header or footer link may start with two slashes" internal/document/header_footer.go \
  's.replace("return !strings.HasPrefix(href, \"//\")", "return true")' $docpkg
mutate "a header or footer may hold a heading" internal/document/header_footer.go \
  's.replace("choices(TypeDoc, TypeParagraph,", "choices(TypeDoc, TypeHeading, TypeParagraph,")' $docpkg
mutate "a header or footer may hold a dynamic block" internal/document/header_footer.go \
  's.replace("choices(TypeDoc, TypeParagraph,", "choices(TypeDoc, TypeDynamic, TypeParagraph,")' $docpkg
mutate "a header or footer may turn its text around" internal/document/header_footer.go \
  's.replace("unicode.IsControl(r) || isTurningCharacter(r)", "unicode.IsControl(r)")' $docpkg
mutate "a header or footer refuses what reaches its limit" internal/document/header_footer.go \
  's.replace("\t\tif l.got > l.max {", "\t\tif l.got >= l.max {")' $docpkg
mutate "a header or footer holds one link too many" internal/document/header_footer.go \
  's.replace("{count.links, kind.links, \"links\"}", "{count.links, kind.links + 1, \"links\"}")' $docpkg
mutate "a header or footer drops what it may not hold as empty" internal/document/header_footer.go \
  's.replace("\t\tdefault:\n\t\t\tempty = false\n", "")' $docpkg
mutate "a header or footer is stored without the check of the band" internal/document/header_footer.go \
  's.replace("\tif err := checkNote(n, kind); err != nil {", "\tif err := checkNote(n, kind); false \x26\x26 err != nil {")' $app -run '^(TestARefusedHeaderAndFooterStoreNothing|TestTheHeaderAndFooterNeverCarryContentOfASpace|TestTheAdministratorsMessageIsNeverMarkup)$'
mutate "a header or footer saves without a fresh login" internal/httpapi/handlers_header_footer.go \
  's.replace("Sensitive(admin), s.handleHeaderFooterSet", "admin, s.handleHeaderFooterSet")' $app -run '^TestChangingTheHeaderAndFooterNeedsAFreshLogin$'
mutate "the header and footer service stores for anyone" internal/headerfooter/headerfooter.go \
  's.replace("\tif !allowed {", "\tif false \x26\x26 !allowed {")' $app -run '^TestOnlyAnAdministratorChangesTheHeaderAndFooter$'
mutate "a header and footer change records nothing before" internal/headerfooter/headerfooter.go \
  's.replace("change := map[string]any{\"before\": before, \"after\": after}", "change := map[string]any{\"after\": after}")' $app -run '^TestTheHeaderAndFooterChangeIsAuditedWithWhatChanged$'
mutate "readers read the header and footer while the part is off" internal/headerfooter/headerfooter.go \
  's.replace("\tif !on {", "\tif false \x26\x26 !on {")' $app -run '^(TestTheHeaderAndFooterAreOffOnANewInstallation|TestTurningThePartOffKeepsWhatWasWritten)$'
mutate "the copy of the header and footer never goes stale" internal/headerfooter/headerfooter.go \
  's.replace("if s.copy.readAt.IsZero() || s.now().Sub(s.copy.readAt) >= freshFor {", "if s.copy.readAt.IsZero() {")' ./internal/headerfooter/
mutate "the header and footer are read again for every reader" internal/headerfooter/headerfooter.go \
  's.replace("if s.copy.readAt.IsZero() || s.now()", "if true || s.now()")' ./internal/headerfooter/
mutate "a save leaves the old header and footer on its node" internal/headerfooter/headerfooter.go \
  's.replace("\ts.Forget()\n\treturn s.adminView(ctx, stored)", "\treturn s.adminView(ctx, stored)")' $app -run '^TestTheHeaderAndFooterCostOneStatementWhenColdAndNoneWhenWarm$'
mutate "turning a part off leaves the header and footer on its node" internal/features/experimental.go \
  's.replace("\t\ts.experimentalChanged()\n", "\t\t_ = s.experimentalChanged\n")' $app -run '^TestTurningThePartOffKeepsWhatWasWritten$'
mutate_web "the band links over plain http" src/components/instance-note.tsx \
  's.replace("const HTTPS_ADDRESS = /^https:", "const HTTPS_ADDRESS = /^https?:")' src/components/instance-note.test.tsx
mutate_web "the band hides where an outside link goes" src/components/instance-note.tsx \
  's.replace("<span className=\"note-host\"> ({link.host})</span>", "")' src/components/instance-note.test.tsx
mutate_web "the band shows a node it does not know" src/components/instance-note.tsx \
  's.replace("if (block.type !== \x27paragraph\x27) return null;", "")' src/components/instance-note.test.tsx
mutate_web "the field of the band offers headings" src/components/header-footer-field.tsx \
  's.replace("      heading: false,\n", "")' src/components/header-footer-field.test.ts
# Spec 088, wave SO1: the security overview judges each step by its weight, holds to the ages of
# System health, is read once per half minute, only for an administrator, and nothing of it is
# read while its part is off.
hard=./internal/hardening/
mutate "a step not started counts for the summary" internal/hardening/hardening.go \
  's.replace("\t\t\tif s.State == Attention {", "\t\t\tif s.State != Done {")' $hard -run '^TestTheAttentionNumberCountsOnlyStepsThatNeedAttention$'
mutate "a critical sub-step that fails is only not started" internal/hardening/hardening.go \
  's.replace("\tcase w == critical:\n", "\tcase false:\n")' $hard -run '^TestABackupFollowsTheAgeOfSystemHealth$'
mutate "one administrator counts as two" internal/hardening/hardening.go \
  's.replace("f.Administrators >= 2", "f.Administrators >= 1")' $hard -run '^TestOneAdministratorIsAStepNotTakenAndTwoAreDone$'
mutate "an administrator without a passkey is fine" internal/hardening/hardening.go \
  's.replace("sub(\"admin_passkey\", f.LocalAdminsWithoutPasskey == 0, critical)", "sub(\"admin_passkey\", true, critical)")' $hard -run '^TestAnAdministratorWithoutAPasskeyOrSecondFactorNeedsAttention$'
mutate "the grace of the second factor lasts for ever" internal/hardening/hardening.go \
  's.replace("f.Now.Sub(f.InstanceCreated) < settings.SecondFactorGrace", "f.Now.Sub(f.InstanceCreated) < 1000*settings.SecondFactorGrace")' $hard -run '^TestTheSecondFactorFollowsTheRuleInForce$'
mutate "plain http on this machine alone needs attention" internal/hardening/hardening.go \
  's.replace("\tw := advisory\n\tif f.PlainToOthers {", "\tw := critical\n\tif f.PlainToOthers {")' $hard -run '^TestHTTPS$'
mutate "the application role owning a table is fine" internal/hardening/hardening.go \
  's.replace("!f.RoleSuperuser \x26\x26 !f.RoleOwnsTables", "!f.RoleSuperuser")' $hard -run '^TestTheDatabaseRoles$'
mutate "a backup at its limit needs attention" internal/hardening/hardening.go \
  's.replace("now.Sub(at) <= limit", "now.Sub(at) < limit")' $hard -run '^TestABackupFollowsTheAgeOfSystemHealth$'
mutate "a failed witness report is done" internal/hardening/hardening.go \
  's.replace("sub(id, ok \x26\x26 within(now, at, limit), w)", "sub(id, within(now, at, limit), w)")' $hard -run '^TestTheWitnessReport$'
mutate "an old look at the export rules still counts" internal/hardening/hardening.go \
  's.replace("within(f.Now, f.ExportRulesSaved, SharingReviewWithin)", "!f.ExportRulesSaved.IsZero()")' $hard -run '^TestPublicSharingIsDoneWhenClosedOrLookedAtLately$'
mutate "the overview never goes stale" internal/hardening/cache.go \
  's.replace("now.Sub(c.readAt) < c.FreshFor", "now.Sub(c.readAt) >= 0")' $hard -run '^TestTheOverviewIsReadOncePerHalfMinute$'
mutate "the overview answers anyone the route lets through" internal/app/security_overview.go \
  's.replace("\tif !allowed {\n\t\treturn hardening.Overview{}, apperr.Forbidden()", "\tif false \x26\x26 !allowed {\n\t\treturn hardening.Overview{}, apperr.Forbidden()")' $app -run '^TestOnlyAnAdministratorSeesTheSecurityOverview$'
mutate "the overview answers while its part is off" internal/httpapi/handlers_security.go \
  's.replace("s.experimental(features.ExperimentalSecurityOverview, s.handleSecurityOverview)", "s.handleSecurityOverview")' $app -run '^TestTheSecurityOverviewIsOffOnANewInstallation$'
mutate "the summary reads the overview while its part is off" internal/httpapi/handlers_security.go \
  's.replace("\tif err != nil || !on {\n\t\treturn list, err", "\tif err != nil || (false \x26\x26 !on) {\n\t\treturn list, err")' $app -run '^(TestNothingOfTheOverviewIsReadWhileItIsOff|TestTheSecurityOverviewIsOffOnANewInstallation)$'
mutate "a guest with an end date still counts as without one" internal/identity/security_counts.go \
  's.replace("type = \x27guest\x27 AND expires_at IS NULL", "type = \x27guest\x27")' $app -run '^TestTheSecurityOverviewFollowsTheInstallation$'
mutate_web "the overview shows the steps that are done while they should hide" src/views/security-overview-model.ts \
  's.replace("step.state !== \x27done\x27", "true")' src/views/security-overview-model.test.ts
# Spec 102, wave TK1: revoking every token is the caller's own and audited per token; the list of
# every token is an administrator's and never holds a secret or its hash; an administrator's revoke
# needs a second factor, keeps a system administrator's token among system administrators, is
# audited and tells the owner; an account holds at most 25 live tokens.
mutate "revoking every token reaches other people's tokens" internal/identity/tokens.go \
  's.replace("WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now() RETURNING id", "WHERE $1::uuid IS NOT NULL AND revoked_at IS NULL AND expires_at > now() RETURNING id")' $app -run '^TestRevokingAllTokensNeedsAFreshLoginAndEndsOnlyTheCallersOwn$'
mutate "revoking every token leaves no trace per token" internal/identity/tokens.go \
  's.replace("if err := s.record(ctx, tx, c, \"token.revoked\", \"user\", c.UserID.String(), map[string]any{\"token_id\": id}); err != nil {", "if err := s.record(ctx, tx, c, \"token.listed\", \"user\", c.UserID.String(), map[string]any{\"token_id\": id}); err != nil {")' $app -run '^TestRevokingAllTokensNeedsAFreshLoginAndEndsOnlyTheCallersOwn$'
mutate "the 26th live token is made" internal/identity/tokens.go \
  's.replace("if live >= MaxLiveTokens {", "if live > MaxLiveTokens {")' $app -run '^TestAnAccountHoldsAtMostTwentyFiveLiveTokens$'
mutate "the module lists every token for anyone" internal/identity/token_list.go \
  's.replace("\tif err := s.requireAdministrator(ctx, c); err != nil {\n\t\treturn nil, 0, err", "\tif err := error(nil); err != nil {\n\t\treturn nil, 0, err")' $app -run '^TestNobodyButAnAdministratorSeesAnotherPersonsTokens$'
mutate "the list of every token carries the hash" internal/identity/token_list.go \
  's.replace("SELECT t.id, t.name, t.scopes,", "SELECT t.id, t.name || encode(t.token_hash, \x27hex\x27), t.scopes,")' $app -run '^TestATokensSecretAppearsInNoAnswerLogOrAuditEvent$'
mutate "an administrator revokes a system administrator's token" internal/identity/token_list.go \
  's.replace("if err := s.mayActOn(ctx, tx, c, owner); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestAnAdministratorRevokesATokenWithAFreshLoginASecondFactorAndAReason$'
mutate "an administrator's revoke leaves no trace" internal/identity/token_list.go \
  's.replace("\"token.revoked\", \"user\", owner.String()", "\"token.looked_at\", \"user\", owner.String()")' $app -run '^TestAnAdministratorRevokesATokenWithAFreshLoginASecondFactorAndAReason$'
mutate "the owner of a revoked token is not told" internal/identity/token_list.go \
  's.replace("return s.send(ctx, tx, AccountMail{To: email, Kind: MailTokenRevoked, Link: s.origin + \"/me/tokens\"})", "return nil")' ./internal/identity/ -run '^TestTheOwnerOfARevokedTokenIsMailed$'
mutate "an administrator revokes without a second factor" internal/httpapi/handlers_tokens.go \
  's.replace("\tif !s.confirmSecondFactor(w, r, in.Code) {\n\t\treturn\n\t}\n", "")' $app -run '^TestAnAdministratorRevokesATokenWithAFreshLoginASecondFactorAndAReason$'
# Suggest mode, the format (spec 105, wave SG2): a proposal lives only in working text, a version
# never holds one, the server binds its author, and an older browser never gets one.
mutate "the refusing gate takes a proposal mark" internal/document/proposals.go \
  's.replace("if g.working \x26\x26 slices.Contains(proposalMarks, m.Type) {", "if slices.Contains(proposalMarks, m.Type) {")' ./internal/document/ -run '^TestTheRefusingGateRefusesEveryProposal$'
mutate "the refusing gate takes the attribute of a proposal" internal/document/proposals.go \
  's.replace("if !g.working || n.Type == TypeDoc || n.Type == TypeText {", "if n.Type == TypeDoc || n.Type == TypeText {")' ./internal/document/ -run '^TestTheRefusingGateRefusesEveryProposal$'
mutate "publishing leaves a proposal in" internal/document/template.go \
  's.replace("raw, err := Marshal(WithoutProposals(n))", "raw, err := Marshal(n)")' ./internal/document/ -run '^TestPublishingLeavesEveryProposalOut$'
mutate "a version takes a text that still holds a proposal" internal/pages/pages.go \
  's.replace("if document.HasProposals(doc) {", "if false \x26\x26 document.HasProposals(doc) {")' ./internal/pages/ -run '^TestAVersionThatStillHoldsAProposalIsRefused$'
mutate "a proposal names someone who was not editing" internal/proposals/proposals.go \
  's.replace("if !f.PartOn || !f.editing(p.By) {", "if !f.PartOn {")' $app -run '^TestAProposalBelongsToSomeoneTheServiceSawEditing$'
mutate "a proposal names someone who may not edit" internal/proposals/proposals.go \
  's.replace("\tif !may {\n", "\tif false \x26\x26 !may {\n")' $app -run '^TestAProposalBelongsToSomeoneTheServiceSawEditing$'
mutate "the author of a proposal changes" internal/proposals/proposals.go \
  's.replace("if r.page != f.PageID || r.author != p.By {", "if r.page != f.PageID {")' $app -run '^TestTheAuthorOfAProposalNeverChanges$'
mutate "a proposal of another page is taken" internal/proposals/proposals.go \
  's.replace("if r.page != f.PageID || r.author != p.By {", "if r.author != p.By {")' $app -run '^TestTheAuthorOfAProposalNeverChanges$'
mutate "a closed proposal comes back without its closer or author" internal/proposals/proposals.go \
  's.replace("if !f.editing(r.author) \x26\x26 !slices.ContainsFunc(r.closers, f.editing) {", "if false {")' $app -run '^TestAProposalThatLeavesTheTextIsClosedAndComesBackOnlyWithItsCloserOrAuthor$'
mutate "a new proposal is taken while the part is off" internal/proposals/proposals.go \
  's.replace("if !f.PartOn || !f.editing(p.By) {", "if !f.editing(p.By) {")' $app -run '^TestWhileThePartIsOffProposalsAreKeptAndNoNewOneIsTaken$'
mutate "an older browser gets the socket and the editor" internal/collab/collab.go \
  's.replace("if err := s.requireFormat(ctx, pageID, level); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestABrowserThatDoesNotKnowProposalsGetsNoSocketWhileThePartIsOn$'
mutate "an older browser's socket outlives turning the part on" internal/collab/collab.go \
  's.replace("if allowed, err := s.formatAllows(ctx, pageID, t.Level); err != nil || !allowed {", "if allowed, err := s.formatAllows(ctx, pageID, t.Level); err != nil || (!allowed \x26\x26 false) {")' $app -run '^TestASocketOpenedBeforeThePartWasTurnedOnEndsThen$'
mutate "the service is not told when the part changes" internal/collab/collab.go \
  's.replace("|| changesParts(m))", "|| false)")' $app -run '^TestASocketOpenedBeforeThePartWasTurnedOnEndsThen$'
mutate "a page that holds a proposal takes an older browser while the part is off" internal/collab/collab.go \
  's.replace("return !open, err", "return open || true, err")' $app -run '^TestAPageThatHoldsAProposalNeedsTheLevelAlsoWithThePartOff$'
mutate "an older browser saves over a draft that holds a proposal" internal/pages/versions.go \
  's.replace("if level \x3c document.FormatLevelProposals \x26\x26 (document.HasProposals(doc) || document.HasProposals(stored)) {", "if false {")' $app -run '^TestADraftThatHoldsAProposalIsKeptFromABrowserThatDoesNotKnowThem$'
mutate "an older browser reads a draft that holds a proposal" internal/pages/versions.go \
  's.replace("if level \x3c document.FormatLevelProposals {", "if false {")' $app -run '^TestADraftThatHoldsAProposalIsKeptFromABrowserThatDoesNotKnowThem$'
mutate "a draft takes a proposal in another person's name" internal/pages/versions.go \
  's.replace("if p.By != c.UserID {", "if false {")' $app -run '^TestADraftThatHoldsAProposalIsKeptFromABrowserThatDoesNotKnowThem$'
mutate "a draft takes a new proposal while the part is off" internal/pages/versions.go \
  's.replace("\t\tif !on {\n", "\t\tif !on \x26\x26 false {\n")' $app -run '^TestADraftThatHoldsAProposalIsKeptFromABrowserThatDoesNotKnowThem$'
mutate "an approver sees the proposals of a draft" internal/pages/approvals.go \
  's.replace("\t\tdoc, err = withoutProposals(doc)\n", "")' $app -run '^TestAnApprovalRoundAsksAboutADraftWithoutItsProposals$'
mutate "suggest mode is turned on while an older release runs" internal/features/experimental.go \
  's.replace("ExperimentalGuidedTemplates, ExperimentalSuggestMode, ExperimentalVirusScanner}", "ExperimentalGuidedTemplates, ExperimentalVirusScanner}")' $app -run '^TestSuggestModeStaysOffWhileAnOlderReleaseRuns$'
# Suggest mode, deciding (spec 105, wave SG3): only someone who may edit lists or decides; the
# decider is always the caller; only its author withdraws a proposal; a closed proposal takes a
# decision only from its closer and only soon after; a decision still in the text after five
# seconds was undone; a credential never reports decisions as applied in an editor; a final
# decision changes only soon after it; its decider may change their mind; a report that changes
# nothing records nothing; a moved page records its decisions, and keeps its rows, in its new space.
mutate "deciding without the edit check" internal/proposals/service.go \
  's.replace("if err := s.perms.RequirePage(ctx, tx, c.UserID, pageID, permissions.PageEdit, uuid.Nil); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestOnlySomeoneWhoMayEditListsOrDecidesProposals$'
mutate "the list of proposals for someone who may not edit" internal/proposals/service.go \
  's.replace("s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.PageEdit, uuid.Nil)", "s.perms.RequirePage(ctx, s.pool, c.UserID, pageID, permissions.ActionPageView, uuid.Nil)")' $app -run '^TestOnlySomeoneWhoMayEditListsOrDecidesProposals$'
mutate "a decision is recorded for another person than the caller" internal/proposals/decisions.go \
  's.replace("outcome{state: stateOpen, decision: decision, by: caller}", "outcome{state: stateOpen, decision: decision, by: row.author}")' $app -run '^TestAReportBeforeTheStoreThatSeesTheProposalLeaveMakesItAccepted$'
mutate "someone withdraws another person's proposal" internal/proposals/decisions.go \
  's.replace("if row, ok := rows[id]; ok \x26\x26 row.author != caller {", "if row, ok := rows[id]; false \x26\x26 ok \x26\x26 row.author != caller {")' $app -run '^TestOnlyItsAuthorWithdrawsAProposal$'
mutate "a closed proposal takes the decision of someone who did not close it" internal/proposals/decisions.go \
  's.replace("if !slices.Contains(row.closers, caller) || !row.recent {", "if !row.recent {")' $app -run '^TestAReportAfterTheStoreClosedAProposalUpgradesItOnlyForItsCloserAndSoon$'
mutate "a closed proposal takes a decision long after it closed" internal/proposals/decisions.go \
  's.replace("if !slices.Contains(row.closers, caller) || !row.recent {", "if !slices.Contains(row.closers, caller) {")' $app -run '^TestAReportAfterTheStoreClosedAProposalUpgradesItOnlyForItsCloserAndSoon$'
mutate "a final decision is replaced long after it" internal/proposals/decisions.go \
  's.replace("if !row.recent || !replaces(row, decision, caller) {", "if !replaces(row, decision, caller) {")' $app -run '^TestAFinalDecisionIsReplacedOnlySoonAfterIt$'
mutate "the person who decided cannot change their mind" internal/proposals/decisions.go \
  's.replace("\tcase row.decidedBy == caller:\n\t\treturn true\n", "")' $app -run '^TestThePersonWhoDecidedMayChangeTheirMind$'
mutate "a report that changes nothing is counted and audited" internal/proposals/decisions.go \
  's.replace("\tcase row.decision == decision:\n\t\treturn false\n", "")' $app -run '^TestAReportThatChangesNothingRecordsNothing$'
mutate "a decision is recorded without the space the page is in" internal/proposals/decisions.go \
  's.replace("space, err := spaceOfPage(ctx, tx, r.PageID)", "space, err := uuid.Nil, error(nil)")' $app -run '^TestADecisionAfterAMoveIsRecordedInTheNewSpace$'
mutate "the rows of proposals stay in the old space after a move" internal/proposals/proposals.go \
  's.replace("UPDATE page_proposals SET space_id = $2 WHERE page_id = ANY($1)", "UPDATE page_proposals SET space_id = space_id WHERE page_id = ANY($1)")' $app -run '^TestAMoveTakesEveryRowOfTheBranchAlong$'
mutate "a store right after a decision undoes it" internal/proposals/proposals.go \
  's.replace("if r.decision == \x22\x22 || !r.staleDecision {", "if r.decision == \x22\x22 {")' $app -run '^TestAReportBeforeTheStoreThatSeesTheProposalLeaveMakesItAccepted$'
mutate "a decision undone in the editor stays and credits its decider" internal/proposals/proposals.go \
  's.replace("if r.decision == \x22\x22 || !r.staleDecision {", "if true {")' $app -run '^TestADecisionStillInTheTextAfterFiveSecondsWasUndone$'
mutate "a later acceptance keeps the words a rejection removed" internal/proposals/decisions.go \
  's.replace("return earlier == decisionAccepted \x26\x26 later == decisionRejected", "return false")' $app -run '^TestOfTwoDecisionsOnOneProposalTheOneThatRemovesWordsCounts$'
mutate "a token reports decisions as applied in an editor" internal/httpapi/handlers_proposals.go \
  's.replace("if in.Applied != nil \x26\x26 (p.ViaToken || p.Approved != nil) {", "if in.Applied != nil \x26\x26 p.Approved != nil {")' $app -run '^TestOnlyABrowserReportsDecisionsItApplied$'
mutate "an approved pending run reports decisions as applied in an editor" internal/httpapi/handlers_proposals.go \
  's.replace("(p.ViaToken || p.Approved != nil)", "p.ViaToken")' $httpapi -run '^TestOnlyABrowsersOwnRequestSaysItAppliedDecisions$'
mutate_web "the editor keeps the words of a rejected addition" src/components/editor/proposals.ts \
  's.replace("if (removesText) goes = true;", "if (removesText) goes = false;")' src/components/editor/proposals.test.ts
mutate_web "the editor joins no paragraph break that goes" src/components/editor/proposals.ts \
  's.replace("tr.join(pos);", "tr.setNodeAttribute(pos, PROPOSAL_ATTRIBUTE, null);")' src/components/editor/proposals.test.ts
mutate_web "the scope of Administration is offered to everyone" src/views/tokens-model.ts \
  's.replace("return TOKEN_SCOPES.filter((scope) => admin || !scope.startsWith(ADMIN_PREFIX));", "return [...TOKEN_SCOPES];")' src/views/tokens-model.test.ts
mutate_web "Revoke all tokens shows with no token" src/views/tokens-model.ts \
  's.replace("(live: number) => live > 0;", "(live: number) => live >= 0;")' src/views/tokens-model.test.ts
# Spec 107, wave HP1: the way to the administrators. No message goes while the form is off or mail
# is not set up; the form is never off without the administrators' own message; only an
# administrator changes it; a flood is stopped per person and for the instance, and a message that
# did not go counts for nothing; the text is checked; the message waits sealed, reaches only who is
# still an administrator, keeps typed words out of the subject and the audit log, and is escaped.
contact=./internal/contact/
# Every test of the contact page, so a mutation of it runs each test that may catch it.
contact_tests='^(TestASignedOutPersonCannotReachTheContactPage|TestASendWhileTheFormIsOffIsRefused|TestASendWhileMailIsNotSetUpIsRefused|TestASendWithoutAnyAdministratorIsRefused|TestChangingTheContactPageNeedsAFreshLogin|TestTheFourthMessageOfAPersonInAnHourIsRefused|TestTheInstanceTakesAtMostThirtyMessagesAnHour|TestAMessageThatDidNotGoDoesNotCountAgainstThePerson|TestTheTextOfAMessageIsChecked|TestAMessageGoesSealedToEveryActiveAdministrator|TestSomeoneNoLongerAnAdministratorWhenTheMailLeavesGetsNothing|TestATokenSendsAMessageOnlyWithItsScope|TestTheServiceSendsOnlyForSomeoneWhoMayUseTheProduct|TestTheFormCannotBeOffWithoutTheAdministratorsOwnMessage|TestOnlyAnAdministratorChangesTheContactPage|TestTheAdministratorsMessageIsNeverMarkup|TestAChangeOfTheContactPageIsAuditedWithWhatChanged)$'
mutate "a message goes while the contact form is off" internal/contact/contact.go \
  's.replace("\tif !v.formOn() {", "\tif false \x26\x26 !v.formOn() {")' $app -run "$contact_tests"
mutate "a message is accepted while mail is not set up" internal/contact/contact.go \
  's.replace("\tif !s.mailer.Ready() {", "\tif false \x26\x26 !s.mailer.Ready() {")' $app -run "$contact_tests"
mutate "the contact form is off without a message of the administrators" internal/contact/contact.go \
  's.replace("\tif !*in.FormEnabled \x26\x26 message == nil {", "\tif false \x26\x26 !*in.FormEnabled \x26\x26 message == nil {")' $app -run "$contact_tests"
mutate "the contact page is changed by anyone" internal/contact/contact.go \
  's.replace("\tif !allowed {\n\t\treturn AdminView{}, apperr.Forbidden()", "\tif false \x26\x26 !allowed {\n\t\treturn AdminView{}, apperr.Forbidden()")' $app -run "$contact_tests"
mutate "the service sends for someone who may not use the product" internal/contact/contact.go \
  's.replace("\tif !allowed {\n\t\treturn Sent{}, apperr.Forbidden()", "\tif false \x26\x26 !allowed {\n\t\treturn Sent{}, apperr.Forbidden()")' $app -run "$contact_tests"
mutate "the text of a message may hold a control character" internal/contact/contact.go \
  's.replace("\tif strings.ContainsFunc(text, isRefusedCharacter) {", "\tif false \x26\x26 strings.ContainsFunc(text, isRefusedCharacter) {")' $contact
mutate "a message may be one character too long" internal/contact/contact.go \
  's.replace("\tcase n > MaxTextCharacters:", "\tcase n > MaxTextCharacters+1:")' $contact
mutate "the audit of a message holds its words" internal/contact/contact.go \
  's.replace("map[string]any{\"recipients\": len(recipients)}", "map[string]any{\"recipients\": len(recipients), \"text\": text}")' $app -run "$contact_tests"
mutate "a message reaches someone who is no longer an administrator" internal/contact/mail.go \
  's.replace("\tif !still {", "\tif false \x26\x26 !still {")' $app -run "$contact_tests"
mutate "typed words reach the subject of the mail" internal/contact/mail.go \
  's.replace("Subject: fmt.Sprintf(mailSubject, instance),", "Subject: fmt.Sprintf(mailSubject, instance) + m.Text,")' $contact
mutate "a line break in the sender's name starts a line of its own" internal/contact/mail.go \
  's.replace("\tname := oneLine(m.SenderName)", "\tname := m.SenderName")' $contact
mutate "the HTML part of the mail is not escaped" internal/contact/mail.go \
  's.replace("\"<pre>\" + html.EscapeString(text) + \"</pre>\"", "\"<pre>\" + html.UnescapeString(text) + \"</pre>\"")' $contact
mutate "a service account receives the message for the administrators" internal/identity/administrators.go \
  's.replace("u.type NOT IN ('"'"'service'"'"', '"'"'example'"'"')", "u.type NOT IN ('"'"'example'"'"')")' $app -run "$contact_tests"
mutate "a message waits in the queue unsealed" internal/app/account_mail.go \
  's.replace("return mail.EnqueueContact(ctx, q, recipient, sealed)", "_ = sealed\n\treturn mail.EnqueueContact(ctx, q, recipient, body)")' $app -run "$contact_tests"
mutate "the contact page changes without a fresh login" internal/httpapi/handlers_contact.go \
  's.replace("Sensitive(admin), s.handleContactSet", "admin, s.handleContactSet")' $app -run "$contact_tests"
mutate "one person's messages have no limit" internal/httpapi/handlers_contact.go \
  's.replace("\tif !s.contactByPerson.allow(person) {", "\tif false \x26\x26 !s.contactByPerson.allow(person) {")' $app -run "$contact_tests"
mutate "the instance takes messages without a limit" internal/httpapi/handlers_contact.go \
  's.replace("\tif !s.contactAll.allow(contactInstanceKey) {", "\tif false \x26\x26 !s.contactAll.allow(contactInstanceKey) {")' $app -run "$contact_tests"
mutate "a refusal by the instance uses up the person's own count" internal/httpapi/handlers_contact.go \
  's.replace("\t\ts.contactByPerson.giveBack(person)\n", "")' $httpapi -run '^TestAPersonRefusedByTheInstanceKeepsTheirOwnCount$'
mutate "a message that did not go counts against the person" internal/httpapi/handlers_contact.go \
  's.replace("\t\ts.contactByPerson.giveBack(c.UserID.String())\n", "")' $app -run "$contact_tests"
# Changing one's own address (spec 108): every test of it, so a mutation runs each test that may
# catch it.
address_tests='^(TestAnAddressLinkThatIsWrongExpiredReplacedOrUsedIsRefused|TestALinkConfirmsOnlyInTheSessionOfTheAccountThatAsked|TestAnAddressTakenByTheTimeOfTheLinkIsRefusedAndTheRequestSaysNothing|TestAnAddressThatIsNoAddressOrTheSameOrReservedIsRefused|TestTheIdentityProviderOwnsTheAddressOfItsAccounts|TestWithoutMailAPersonCannotAskForANewAddressThemselves|TestAProposalWaitsUntilTheHolderAcceptsItWithAFreshLogin|TestAProposalCanBeDeclined|TestNoAddressIsProposedWhileMailIsSetUp|TestProposingAnAddressNeedsAFreshLogin|TestAskingForANewAddressMailsBothAndChangesNothingYet|TestAskingForANewAddressNeedsAFreshLogin|TestAProposalThatExpiredOrWhoseAddressChangedIsNotAccepted|TestAnAcceptedProposalEndsWaitingResetLinks|TestOnlyASystemAdministratorProposesAnAddressForOne|TestAProposalCannotTakeAnAddressInUse|TestAFloodOfAddressChangesIsRefused|TestARefusedRequestDoesNotCountAgainstTheLimit|TestAResetCancelsAWaitingChangeAndAChangeEndsWaitingResetLinks|TestAChangeTellsBothAddressesAndMovesTheLogin|TestAWaitingChangeCanBeCancelled|TestALinkIsRefusedWhenTheAccountChangedSinceItWasAsked|TestATokenAsksForAChangeOfAddressAndNeverFollowsTheLink|TestAServiceAccountHasNoAddressToChange)$'
# The address a link replaces also tells the accounts apart, so the two checks go together here.
mutate "a link of another account changes this one's address" internal/identity/email_change.go \
  's.replace("owner == nil || *owner != c.UserID || h.mayChangeAddress() != nil || data.From != h.email {", "owner == nil || h.mayChangeAddress() != nil {")' $app -run "$address_tests"
mutate "a link holds after the account's address changed" internal/identity/email_change.go \
  's.replace(" || data.From != h.email {", " {")' $app -run "$address_tests"
mutate "an account of an identity provider changes its address here" internal/identity/email_change.go \
  's.replace("\tif h.source != SourceLocal {", "\tif false \x26\x26 h.source != SourceLocal {")' $app -run "$address_tests"
mutate "a service account gets an address proposed" internal/identity/email_change.go \
  's.replace("\tif h.typ == TypeService || h.typ == TypeExample {", "\tif false \x26\x26 h.typ == TypeService || h.typ == TypeExample {")' $app -run "$address_tests"
mutate "a change is asked while mail is not set up" internal/identity/email_change.go \
  's.replace("\tif !s.MailReady() {\n\t\treturn WaitingAddress{}", "\tif false \x26\x26 !s.MailReady() {\n\t\treturn WaitingAddress{}")' $app -run "$address_tests"
mutate "an administrator proposes an address while mail is set up" internal/identity/email_change.go \
  's.replace("\tif s.MailReady() {\n\t\treturn apperr.Conflict(\"mail_set_up\"", "\tif false \x26\x26 s.MailReady() {\n\t\treturn apperr.Conflict(\"mail_set_up\"")' $app -run "$address_tests"
mutate "an administrator proposes an address for a system administrator" internal/identity/email_change.go \
  's.replace("\t\tif err := s.mayActOn(ctx, tx, c, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\th, err := lockAddressHolder(ctx, tx, id)", "\t\th, err := lockAddressHolder(ctx, tx, id)")' $app -run "$address_tests"
mutate "a proposal that expired is accepted" internal/identity/email_change.go \
  's.replace("kind = $2 AND expires_at > $3\n\t\t\tRETURNING", "kind = $2 AND $3::timestamptz IS NOT NULL\n\t\t\tRETURNING")' $app -run "$address_tests"
mutate "a proposal holds after the account's address changed" internal/identity/email_change.go \
  's.replace("\t\tif data.From != h.email {", "\t\tif false \x26\x26 data.From != h.email {")' $app -run "$address_tests"
mutate "a followed link leaves the reset links of the old address" internal/identity/email_change.go \
  's.replace("\t\t// Reset links first: a reset running now holds its own link and then drops this change,\n\t\t// so taking them in that order too keeps the two from waiting on each other.\n\t\tif err := deleteChallengesOf(ctx, tx, c.UserID, challengeReset); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run "$address_tests"
mutate "an accepted proposal leaves the reset links of the old address" internal/identity/email_change.go \
  's.replace("\t\t// Reset links first, as when a link is followed (D15).\n\t\tif err := deleteChallengesOf(ctx, tx, c.UserID, challengeReset); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run "$address_tests"
mutate "the old address is not told that a change was asked" internal/identity/email_change.go \
  's.replace("AccountMail{To: h.email, Kind: MailEmailChangeRequested}", "AccountMail{To: address, Kind: MailEmailChangeRequested}")' $app -run "$address_tests"
mutate "a password reset leaves a waiting change of address" internal/identity/lifecycle.go \
  's.replace("\t\tif err := deleteChallengesOf(ctx, tx, u.ID, challengeEmailChange); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run "$address_tests"
mutate "a change of address is asked without a fresh login" internal/httpapi/handlers_email.go \
  's.replace("Sensitive(SessionOnly(me)), s.handleAddressChange", "SessionOnly(me), s.handleAddressChange")' $app -run "$address_tests"
mutate "a proposal is accepted without a fresh login" internal/httpapi/handlers_email.go \
  's.replace("Sensitive(SessionOnly(me)), s.handleAddressProposalAccept", "SessionOnly(me), s.handleAddressProposalAccept")' $app -run "$address_tests"
mutate "an address is proposed without a fresh login" internal/httpapi/handlers_email.go \
  's.replace("Sensitive(SessionOnly(Permission(identity.PermAdministrator))), s.handleAddressPropose", "SessionOnly(Permission(identity.PermAdministrator)), s.handleAddressPropose")' $app -run "$address_tests"
mutate "a replaced link keeps working" internal/identity/email_change.go \
  's.replace("\t\tif err := deleteChallengesOf(ctx, tx, c.UserID, challengeEmailChange); err != nil {\n\t\t\treturn err\n\t\t}\n\t\ttoken, err := s.NewChallenge", "\t\ttoken, err := s.NewChallenge")' $app -run "$address_tests"
mutate "one account asks for changes of address without a limit" internal/httpapi/handlers_email.go \
  's.replace("\tif !s.emailChanges.allow(account) {", "\tif false \x26\x26 !s.emailChanges.allow(account) {")' $app -run "$address_tests"
mutate "a new address gets links without a limit" internal/httpapi/handlers_email.go \
  's.replace("\tif !s.mailsTo.allow(recipient) {", "\tif false \x26\x26 !s.mailsTo.allow(recipient) {")' $app -run "$address_tests"
mutate "a refused change of address counts against the account" internal/httpapi/handlers_email.go \
  's.replace("\t\ts.emailChanges.giveBack(account)\n\t\ts.mailsTo.giveBack(recipient)\n\t\ts.fail(w, r, err)", "\t\ts.mailsTo.giveBack(recipient)\n\t\ts.fail(w, r, err)")' $app -run "$address_tests"

# Wave HD1 (spec 109): small hardening lines of blueprint 06, and the rules beside them.
mutate "a passkey whose counter falls leaves no trace" internal/identity/passkeys.go \
  's.replace("fell := cred.Authenticator.CloneWarning", "fell := false")' $app -run '^TestAPasskeyWhoseCounterFallsIsAuditedAndStillWorks$'
mutate "the policy of the app names no report-to" internal/webui/webui.go \
  's.replace("\t\t\"; report-to \" + cspEndpointName\n", "\t\t\"\" + cspEndpointName[:0]\n")' ./internal/webui/ -run '^TestThePolicyOfTheAppNamesWhereViolationsGo$'
mutate "one address sends reports of the policy without a limit" internal/httpapi/handlers_csp.go \
  's.replace("if !s.cspReportsByAddress.allow(addressKey(metaFrom(r).IP)) || ", "if ")' $httpapi -run '^TestTheReportRouteRefusesWhatIsNoReportAndAFlood$'
mutate "a report of the policy logs the whole blocked address" internal/httpapi/handlers_csp.go \
  's.replace("Blocked: originOnly(legacy.Report.BlockedURI)", "Blocked: shortField(legacy.Report.BlockedURI)")' $httpapi -run '^TestAReportOfThePolicyIsLoggedWithoutPathOrQuery$'
mutate "a report of the policy from elsewhere is refused" internal/httpapi/server.go \
  's.replace("\tcop.AddInsecureBypassPattern(\"POST \" + CSPReportPath)\n", "")' $app -run '^TestABrowserReportOfThePolicyIsTakenWithoutASession$'
mutate "a group keeps the marks that turn text around" internal/identity/groups.go \
  's.replace("plaintext.WithoutDirectionMarks(name)", "plaintext.WithoutDirectionMarks(\"\") + name")' ./internal/identity/ -run '^TestGroupAndServiceAccountNamesLoseTheMarksThatTurnTextAround$'
mutate "a service account keeps the marks that turn text around" internal/identity/lifecycle.go \
  's.replace("plaintext.WithoutDirectionMarks(name)", "plaintext.WithoutDirectionMarks(\"\") + name")' ./internal/identity/ -run '^TestGroupAndServiceAccountNamesLoseTheMarksThatTurnTextAround$'
mutate "a role keeps the marks that turn text around" internal/permissions/roles.go \
  's.replace("plaintext.WithoutDirectionMarks(in.Name)", "plaintext.WithoutDirectionMarks(\"\") + in.Name")' $perms -run '^TestARoleNameLosesTheMarksThatTurnTextAround$'
mutate "a template keeps the marks that turn text around" internal/templates/templates.go \
  's.replace("plaintext.WithoutDirectionMarks(name)", "plaintext.WithoutDirectionMarks(\"\") + name")' ./internal/templates/ -run '^TestATemplateNameLosesTheMarksThatTurnTextAround$'
mutate "an import keeps the marks that turn text around" internal/exchange/import.go \
  's.replace("plaintext.WithoutDirectionMarks(run.Filename)", "plaintext.WithoutDirectionMarks(\"\") + run.Filename")' $app -run '^TestTheNameOfAnImportLosesTheMarksThatTurnTextAround$'
mutate "the sweep takes any old file of the data folder" internal/exchange/tempfiles.go \
  's.replace("!hasTempPrefix(entry.Name())", "hasTempPrefix(\"\")")' ./internal/exchange/ -run '^TestTheSweepRemovesOnlyOldFilesOfImportsAndExports$'
mutate "the sweep takes a file a job still works on" internal/exchange/tempfiles.go \
  's.replace("if info.ModTime().After(cutoff) {", "if info.ModTime().After(time.Now().Add(time.Hour)) {")' ./internal/exchange/ -run '^TestTheSweepRemovesOnlyOldFilesOfImportsAndExports$'
mutate "a build carries a secret without a warning" internal/sites/build.go \
  's.replace("if looksLikeSecret(document.Text(p.doc)) {\n\t\tb.report.Secrets", "if false {\n\t\tb.report.Secrets")' $app -run '^TestAPageThatSeemsToHoldASecretIsNamedInTheReport$'
mutate "a preview shows a secret without a warning" internal/sites/build.go \
  's.replace("if looksLikeSecret(document.Text(p.doc)) {\n\t\treport.Secrets", "if false {\n\t\treport.Secrets")' $app -run '^TestAPageThatSeemsToHoldASecretIsNamedInTheReport$'
mutate "the people of a space are ranked by their views" internal/analytics/reports.go \
  's.replace("ORDER BY 2, 1 LIMIT $3", "ORDER BY 6 DESC, 2 LIMIT $3")' $app -run '^TestThePeopleOfASpaceAreListedByNameNotByActivity$'
mutate "the clean-up of sessions uses the configured idle time only" internal/identity/factors.go \
  's.replace("s.idleLimit(ctx, s.pool).Seconds(), s.maxAge", "s.idle.Seconds(), s.maxAge")' $app -run '^TestTheSessionCleanUpFollowsTheIdleTimeOfTheSettings$'
mutate "a draft goes before its warning has run its course" internal/pages/schedule.go \
  's.replace("\n\t\t\tAND warned_at IS NOT NULL AND warned_at < now() - make_interval(days => $2)`, days, draftWarningDays)", "`, days)")' $app -run '^TestADraftIsNeverRemovedBeforeItsWarningHasRunItsCourse$'
mutate "a read of the audit log leaves out the object it was read for" internal/httpapi/handlers.go \
  's.replace("\"filter_object_id\": f.ObjectID, ", "")' $app -run '^TestReadingTheAuditLogRecordsEveryFilter$'
mutate "a read of the audit of a space leaves no event" internal/pages/lists.go \
  's.replace("c.Event(\"space.audit_viewed\", ", "c.Event(\"space.audit_listed\", ")' $app -run '^TestReadingTheAuditOfASpaceLeavesAnEvent$'
mutate "the clean-up of public links takes the live ones" internal/sites/links.go \
  's.replace("return !live[hash] }", "return live[hash] }")' $app -run '^TestThePublicAddressOfALinkIsShownOnceAndKeptAsAHash$'
mutate "a link of the previous release is known by its hash alone" internal/sites/links.go \
  's.replace("COALESCE(token_hash, sha256(convert_to(token, \x27UTF8\x27)))", "token_hash")' $app -run '^TestALinkOfThePreviousReleaseKeepsWorking$'
mutate "a public link is kept under another hash than its address" internal/sites/links.go \
  's.replace("hashOfToken(token), c.UserID)", "hashOfToken(\"\"), c.UserID)")' $app -run '^TestThePublicAddressOfALinkIsShownOnceAndKeptAsAHash$'
# Spec 110, wave RL1: limits on requests, and failed logins counted for every node.
mutate "a session has no limit" internal/httpapi/person_limits.go \
  's.replace("case !s.personLimits.sessions.allow(p.User.ID.String()):", "case false:")' $httpapi -run '^TestEverySessionOfAPersonCountsTowardsOneLimit$'
mutate "a session searches without a limit" internal/httpapi/person_limits.go \
  's.replace("case s.heavyOverLimit(r, p):", "case false:")' $httpapi -run '^TestHeavyRequestsOfAPersonStopAt120AMinute$'
mutate "a token searches without the limit of its person" internal/httpapi/credentials.go \
  's.replace("case s.heavyOverLimit(r, p):", "case false:")' $httpapi -run '^TestHeavyRequestsCountThroughEveryCredentialOfAPerson$'
mutate "the heavy limit counts every request" internal/httpapi/person_limits.go \
  's.replace("return classOf(r) == classHeavy \x26\x26 !s.personLimits.heavy.allow(", "return !s.personLimits.heavy.allow(")' $httpapi -run '^TestHeavyRequestsOfAPersonStopAt120AMinute$'
mutate "sessions skip the limits of their person" internal/httpapi/server.go \
  's.replace("\treturn s.sessionMayGoOn(w, r, p)\n", "\treturn true\n")' $app -run '^TestASessionPastItsLimitIsToldWhenToTryAgainAndAuditedOnce$'
mutate "a limited session is not told when to try again" internal/httpapi/person_limits.go \
  's.replace("\tw.Header().Set(\"Retry-After\", strconv.Itoa(rateLimitedRetrySeconds))\n", "\t_ = strconv.Itoa(rateLimitedRetrySeconds)\n")' $app -run '^TestASessionPastItsLimitIsToldWhenToTryAgainAndAuditedOnce$'
mutate "a limited session leaves no note" internal/httpapi/person_limits.go \
  's.replace("if err := s.deps.Identity.RecordSessionRateLimited(r.Context(), s.caller(r), limit); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestASessionPastItsLimitIsToldWhenToTryAgainAndAuditedOnce$'
mutate "a node asks the database about every try past its own limit" internal/httpapi/login_limits.go \
  's.replace("if !s.loginByIP.allow(keys.address) || !s.loginByAcc.allow(keys.accountAtAddress) || !s.loginByAllIPs.allow(keys.account) {", "if false {")' $app -run '^TestAFloodPastTheLimitOfANodeAsksNothingOfTheDatabase$'
mutate "an address guesses on every node anew" internal/httpapi/login_limits.go \
  's.replace("if failures[keys.address] >= loginTriesPerAddress ||", "if false ||")' $app -run '^TestGuessesFromOneAddressCountOnEveryNode$'
mutate "an account at one address guesses on every node anew" internal/httpapi/login_limits.go \
  's.replace("|| failures[keys.accountAtAddress] >= loginTriesPerAccountAtAddress ||", "|| false ||")' $app -run '^TestWrongPasswordsCountOnEveryNode$'
mutate "a failed login is counted on its own node only" internal/httpapi/handlers.go \
  's.replace("if err := s.deps.Identity.CountLoginFailure(r.Context(), keys.all(), loginWindow); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestWrongPasswordsCountOnEveryNode$'
mutate "a good login keeps the failures of its address" internal/httpapi/login_limits.go \
  's.replace("\treturn s.deps.Identity.ForgetLoginFailures(ctx, keys.accountAtAddress)", "\treturn nil")' $app -run '^TestAGoodLoginEndsTheSharedCountOfItsAddress$'
mutate "a failure after an ended window adds to the old count" internal/identity/login_failures.go \
  's.replace("failures = CASE WHEN login_failures.window_ends_at > now() THEN login_failures.failures + 1 ELSE 1 END", "failures = login_failures.failures + 1")' ./internal/identity/ -run '^TestAnEndedWindowOfLoginFailuresStartsAgainAndIsCleanedUp$'
mutate "the keys of failed logins are kept in the clear" internal/identity/login_failures.go \
  's.replace("sum, err := s.keyring.Fingerprint(loginLimitPurpose, []byte(key))", "sum, err := []byte(key), error(nil)")' ./internal/identity/ -run '^TestLoginFailuresKeepNoAddressAndEndWithTheirWindow$'
mutate "the clean-up keeps the counts of failed logins" internal/identity/factors.go \
  's.replace("DELETE FROM login_failures WHERE window_ends_at < now()", "DELETE FROM login_failures WHERE false")' ./internal/identity/ -run '^TestAnEndedWindowOfLoginFailuresStartsAgainAndIsCleanedUp$'
# The virus scanner (spec 111).
vscan=./internal/virusscan/
scanner_tests='^(TestAScannerThatIsDownKeepsTheFileInQuarantineAndTriesAgain|TestAScannerThatIsDownIsNamedAndAFileThatWaitsLongNeedsAttention|TestARejectedFileStaysRejectedWhenScannedAgainOrTurnedOff|TestANewVersionWaitsWhileTheOneBeforeStillOpens|TestAScannerThatGivesNoVerdictKeepsTheFileUntilOneDoes|TestWithoutAScannerConfiguredFilesWait|TestEICARIsRejectedAndNeverServed|TestACleanFileIsReleasedAfterItsScan|TestAFileInQuarantineIsLeftOutOfExportsCopiesAndPublicLinks|TestAFileInQuarantineStaysOutOfZipsAndBundlesAndAReleaseCarriesItsState|TestWithTheScannerOffEveryFileOpensAtOnce|TestOnlyAnAdministratorSeesTheQuarantine|TestTheScannerStaysOffWhileAnOlderReleaseRuns|TestAFileFromABundleWaitsForTheScanner|TestAFilePastTheScannerLimitsWaitsUntilSomeoneActs|TestClamdAtItsLimitsIsTooLargeToScanAndNoFinding)$'
mutate "a file that waits for the scanner opens" internal/attachments/quarantine.go \
  's.replace("\treturn nil, errBeingScanned()\n}", "\treturn g.Store.Open(ctx, key)\n}")' $app -run "$scanner_tests"
mutate "a file the scanner rejected opens" internal/attachments/quarantine.go \
  's.replace("\t\treturn nil, errRejected()\n", "\t\treturn g.Store.Open(ctx, key)\n")' $app -run "$scanner_tests"
mutate "an uploaded file does not wait for the scanner" internal/attachments/attachments.go \
  's.replace("if err := quarantineNew(ctx, tx, a.ID, in.key); err != nil {", "if err := error(nil); err != nil {")' $app -run "$scanner_tests"
mutate "a file from a bundle does not wait for the scanner" internal/attachments/imported.go \
  's.replace("return key, quarantineNew(ctx, tx, f.ID, key)", "return key, nil")' $app -run "$scanner_tests"
mutate "a copied file leaves the quarantine behind" internal/attachments/attachments.go \
  's.replace("if err := carryQuarantine(ctx, tx, src.key, key, id); err != nil {", "if err := error(nil); err != nil {")' $app -run "$scanner_tests"
mutate "a file copied for a release leaves the quarantine behind" internal/attachments/released.go \
  's.replace("if err := carryQuarantine(ctx, tx, key, newKey, id); err != nil {", "if err := error(nil); err != nil {")' $app -run "$scanner_tests"
mutate "a scan without a verdict passes the file" internal/attachments/scanning.go \
  's.replace("\t\treturn s.noteNoVerdict(ctx, w, err)\n", "\t\treturn s.settle(ctx, w, verdictPassed, \"\")\n")' $app -run "$scanner_tests"
mutate "a file with a finding passes" internal/attachments/scanning.go \
  's.replace("return s.settle(ctx, w, verdictRejected, verdict.Finding)", "return s.settle(ctx, w, verdictPassed, verdict.Finding)")' $app -run "$scanner_tests"
mutate "turning the scanner off releases rejected files" internal/attachments/scanning.go \
  's.replace("QuarantinePending, releaseBatch)", "QuarantineRejected, releaseBatch)")' $app -run "$scanner_tests"
mutate "a zip of files holds a file in quarantine" internal/attachments/versions.go \
  's.replace("return a.Quarantine != \"\" })", "return false })")' $app -run "$scanner_tests"
mutate "a bundle export stops at a file in quarantine" internal/exchange/bundle.go \
  's.replace("if apperr.IsNotFound(err) {\n\t\t\t\t// A file that is gone, or in the quarantine", "if false {\n\t\t\t\t// A file that is gone, or in the quarantine")' $app -run "$scanner_tests"
mutate "anyone sees the quarantine" internal/app/virus_scanner.go \
  's.replace("\tif err := a.requireAdministrator(ctx, c); err != nil {\n\t\treturn VirusScannerView{}, err\n\t}\n", "")' $app -run "$scanner_tests"
mutate "anyone asks for a file to be scanned again" internal/app/virus_scanner.go \
  's.replace("\tif err := a.requireAdministrator(ctx, c); err != nil {\n\t\treturn err\n\t}\n", "")' $app -run "$scanner_tests"
mutate "an older release can run with the scanner on" internal/features/experimental.go \
  's.replace("ExperimentalGuidedTemplates, ExperimentalSuggestMode, ExperimentalVirusScanner}", "ExperimentalGuidedTemplates, ExperimentalSuggestMode}")' $app -run "$scanner_tests"
mutate "a clamd error reads as clean" internal/virusscan/clamd.go \
  's.replace("\treturn Verdict{}, clamdError(answer)\n", "\treturn Verdict{Clean: true}, nil\n")' $vscan -run '^TestAClamdAnswerThatIsNoVerdictIsNeverClean$'
mutate "a clamd finding reads as clean" internal/virusscan/clamd.go \
  's.replace("return Verdict{Finding: finding}, nil", "return Verdict{Clean: true}, nil")' $vscan -run '^TestClamdFindsEICAR$'
mutate "a file the ICAP server changed reads as clean" internal/virusscan/icap.go \
  's.replace("\tif !back.statusOK {\n\t\treturn Verdict{Finding: unnamedFinding}, nil", "\tif !back.statusOK {\n\t\treturn Verdict{Clean: true}, nil")' $vscan -run '^TestICAPRejectsAFileTheServer(Changed|SendsBackChanged)$'
mutate "a file the ICAP server sent back changed reads as clean" internal/virusscan/icap.go \
  's.replace("if !back.body.same(sent) {", "if false {")' $vscan -run '^TestICAPRejectsAFileTheServerSendsBackChanged$'
mutate "an ICAP finding beside a pass is not heard" internal/virusscan/icap.go \
  's.replace("if finding := icapFinding(header); finding != \"\" {", "if finding := icapFinding(header); false && finding != \"\" {")' $vscan -run '^Test(AnICAPFindingCountsWhateverTheStatus|ICAPRejectsAFileTheServerSendsBackChanged)$'
mutate "an ICAP pass before the whole file counts" internal/virusscan/icap.go \
  's.replace("\t\tif err := send.wait(); err != nil {\n\t\t\treturn Verdict{}, err\n\t\t}\n\t\treturn Verdict{Clean: true}, nil", "\t\treturn Verdict{Clean: true}, nil")' $vscan -run '^TestAnICAPPassBeforeTheWholeFileIsNoVerdict$'
mutate "clamd at its limits is a finding" internal/virusscan/clamd.go \
  's.replace("if strings.HasPrefix(finding, clamdLimitsFinding) {", "if false {")' $vscan -run '^TestClamdsOwnLimitsMeanTooLargeToScan$'
mutate "clamd at its stream limit is only no verdict" internal/virusscan/clamd.go \
  's.replace("if strings.HasPrefix(answer, clamdStreamTooLong) {", "if false {")' $vscan -run '^TestClamdsOwnLimitsMeanTooLargeToScan$'
mutate "a file past the limit is sent" internal/virusscan/limits.go \
  's.replace("if size > l.MaxFile {", "if false {")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "a file inside past the limit is passed on" internal/virusscan/limits.go \
  's.replace("if held.size > w.limits.MaxFile {", "if false {")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "files inside past the scan limit together are passed on" internal/virusscan/limits.go \
  's.replace("if w.unpacked > w.limits.MaxScan {", "if false {")' $vscan -run '^TestMembersPastTheScanLimitTogetherAreTooLargeToScan$'
mutate "archives nest without end" internal/virusscan/limits.go \
  's.replace("if depth > maxDepth {", "if false {")' $vscan -run '^TestArchivesNestedPastTheDepthAreTooLargeToScan$'
mutate "an archive holds any number of files" internal/virusscan/limits.go \
  's.replace("if w.members > maxMembers {", "if false {")' $vscan -run '^TestAnArchiveOfTooManyMembersIsTooLargeToScan$'
mutate "an encrypted member is passed on" internal/virusscan/limits.go \
  's.replace("if m.Flags&zipEncrypted != 0 {", "if false {")' $vscan -run '^TestAnArchiveThatCannotBeReadThroughIsNeverPassedOn$'
mutate "a zip is not read through" internal/virusscan/limits.go \
  's.replace("\t\treturn w.zip(zr, depth)\n", "\t\t_ = zr\n\t\treturn nil\n")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "a file that is a zip and more is read as a zip only" internal/virusscan/limits.go \
  's.replace("\tif err := w.asZip(r, size, head, depth); err != nil {", "\tif err := w.asZip(r, size, head, depth); err != nil || true {")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "a folder that holds bytes is skipped unread" internal/virusscan/limits.go \
  's.replace("m.FileInfo().IsDir() \x26\x26 m.CompressedSize64 == 0", "m.FileInfo().IsDir()")' $vscan -run '^TestAnArchiveThatCannotBeReadThroughIsNeverPassedOn$'
mutate "a broken zip is passed on" internal/virusscan/limits.go \
  's.replace("return fmt.Errorf(\"virusscan: a zip that cannot be read: %v: %w\", zipErr, ErrCannotInspect)", "return nil")' $vscan -run '^TestAnArchiveThatCannotBeReadThroughIsNeverPassedOn$'
mutate "a gzip is not read through" internal/virusscan/limits.go \
  's.replace("if err := w.gzip(io.NewSectionReader(r, 0, size), depth); err != nil {", "if err := error(nil); err != nil {")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "a tar is not read through" internal/virusscan/limits.go \
  's.replace("return w.tar(tar.NewReader(io.NewSectionReader(r, 0, size)), depth)", "return nil")' $vscan -run '^TestAFileOrAFileInsideItPastTheLimitIsTooLargeToScan$'
mutate "the check outlasts its time" internal/virusscan/limits.go \
  's.replace("\tif err := c.ctx.Err(); err != nil {\n\t\treturn 0, err\n\t}\n\treturn c.r.Read(p)", "\treturn c.r.Read(p)")' $vscan -run '^TestTheCheckStopsWhenItsTimeIsUp$'
mutate "the scanner gets a file past the limits" internal/attachments/scanning.go \
  's.replace("s.scanning.Limits.Inspect(scanCtx, f, s.scanning.TempDir)", "virusscan.Limits{MaxFile: 1 << 40, MaxScan: 1 << 40}.Inspect(scanCtx, f, s.scanning.TempDir)")' $app -run "$scanner_tests"
mutate "a file too large to scan is tried again by itself" internal/attachments/scanning.go \
  's.replace("untilAsked := problem == ProblemTooLarge || problem == ProblemCannotInspect", "untilAsked := problem == \"\"")' $app -run "$scanner_tests"
mutate "a file too large to scan is not named so" internal/attachments/scanning.go \
  's.replace("\tcase errors.Is(cause, virusscan.ErrTooLarge):\n\t\treturn ProblemTooLarge\n", "")' $app -run "$scanner_tests"
mutate "the scanner's limits may hold no file" internal/config/config.go \
  's.replace("if c.VirusScannerMaxScanMiB < c.VirusScannerMaxFileMiB {", "if false {")' ./internal/config/ -run '^TestTheVirusScannerLimitsDefaultToClamdsAndMustHoldAFile$'
mutate "clamd gets other limits than the server" compose.yaml \
  's.replace("CLAMD_CONF_MaxFileSize: ${KENWERK_VIRUS_SCANNER_MAX_FILE_MIB:-100}M", "CLAMD_CONF_MaxFileSize: 100M")' $app -run '^TestClamdGetsTheLimitsOfTheServer$'
mutate "the copies the scanner sends stay behind" internal/exchange/tempfiles.go \
  's.replace("\"bundle-\", virusscan.TempPrefix}", "\"bundle-\", virusscan.TempPrefix + \"never\"}")' ./internal/exchange/ -run '^TestTheSweepRemovesOnlyOldFilesOfImportsAndExports$'
mutate "any ICAP answer reads as clean" internal/virusscan/icap.go \
  's.replace("return Verdict{}, fmt.Errorf(\"virusscan: the ICAP server answered %d\", code)", "return Verdict{Clean: true}, nil")' $vscan -run '^TestAnICAPAnswerThatIsNoVerdictIsNeverClean$'
# Wave HS1 (spec 113): what needs a person reaches the administrators, and where a finder reports.
# Every test of the alerts, so a mutation of them runs each test that may catch it.
alert_tests='^(TestWithoutMailAnAlertIsAuditedAsNotMailedAndDoesNotWait|TestASecondAlertWithinTheHourWaitsAndGoesAfterTheHour|TestBurstsAlertAtTheirThresholdAndNotBelow|TestWithoutMailOneBurstIsToldOnce|TestFailedLoginsOutsideTheWindowDoNotAlert|TestTheFirstRunOfTheAlertsLooksOnlyForward|TestBecomingAnAdministratorThroughAGroupTellsEveryAdministratorTheActorIncluded|TestAGrantToADisabledAccountIsNoNewAdministrator|TestARecoveredAccessIsTold|TestAnAlertMailNamesNobodyAndSkipsWhoIsNoLongerAnAdministrator|TestAnAlertOfAKindThisReleaseDoesNotKnowIsDropped)$'
mutate "an alert of a kind is mailed again within the hour" internal/alerts/alerts.go \
  's.replace("now.Sub(*st.toldAt) < MailAtMostEvery", "now.Sub(*st.toldAt) < 0")' $app -run "$alert_tests"
mutate "an alert within the hour is dropped instead of waiting" internal/alerts/alerts.go \
  's.replace("< MailAtMostEvery) {\n\t\treturn saveState(", "< MailAtMostEvery) {\n\t\tst.waiting = false\n\t\treturn saveState(")' $app -run "$alert_tests"
mutate "without mail an alert is not audited" internal/alerts/alerts.go \
  's.replace("\tready := s.mailer.Ready()\n", "\tready := s.mailer.Ready()\n\tif !ready {\n\t\treturn saveState(ctx, tx, r.kind, st)\n\t}\n")' $app -run "$alert_tests"
mutate "an alert reaches only one administrator" internal/alerts/alerts.go \
  's.replace("for _, r := range recipients {", "for _, r := range recipients[:min(1, len(recipients))] {")' $app -run "$alert_tests"
mutate "the first run of the alerts mails about the past" internal/alerts/alerts.go \
  's.replace("\tif isNew \x26\x26 r.seed != nil {", "\tif false \x26\x26 isNew \x26\x26 r.seed != nil {")' $app -run "$alert_tests"
mutate "a burst one below its threshold alerts" internal/alerts/alerts.go \
  's.replace("raised: n >= threshold,", "raised: n >= threshold-1,")' $app -run "$alert_tests"
mutate "one burst is told twice" internal/alerts/alerts.go \
  's.replace("\t\t\tsince = *st.toldAt\n", "")' $app -run "$alert_tests"
mutate "failed logins before the window count" internal/alerts/alerts.go \
  's.replace("since := now.Add(-BurstWindow)", "since := now.Add(-2 * BurstWindow)")' $app -run "$alert_tests"
mutate "failures of the second factor are not counted" internal/alerts/alerts.go \
  's.replace("[]string{actionLogin, actionLoginFactor}", "[]string{actionLogin}")' $app -run "$alert_tests"
mutate "an alert mail reaches someone who is no longer an administrator" internal/alerts/mail.go \
  's.replace("\tif !still {", "\tif false \x26\x26 !still {")' $app -run "$alert_tests"
mutate "an alert of an unknown kind is mailed without words" internal/alerts/mail.go \
  's.replace("\tif _, known := kindWords[m.Kind]; !known {", "\tif _, known := kindWords[m.Kind]; false \x26\x26 !known {")' $app -run "$alert_tests"
mutate "joining a group that holds administrator is not seen" internal/identity/administrators.go \
  's.replace("\n\t\t\tOR (g.subject_type = \x27group\x27 AND u.id IN (SELECT gm.user_id FROM group_members gm WHERE gm.group_id = g.subject_id))", "")' $app -run "$alert_tests"
mutate "a grant the one rule does not honour makes an administrator" internal/identity/administrators.go \
  's.replace("AND perm_has_global(u.id, $1)", "AND $1 \x3c\x3e \x27\x27")' $app -run "$alert_tests"
mutate "a failed daily check of the chain is no problem" internal/health/health.go \
  's.replace("\tif f.AuditChecked \x26\x26 !f.AuditCheckOK {", "\tif false {")' $health -run '^TestAFailedDailyCheckOfTheChainIsAProblemAboveEverythingElse$'
mutate "a daily check of the chain two days old does not warn" internal/health/health.go \
  's.replace("f.Now.Sub(f.AuditCheckAt) \x3e AuditCheckWarnAfter", "f.Now.Sub(f.AuditCheckAt) \x3e 2*AuditCheckWarnAfter")' $health -run '^TestADailyCheckOfTheChainOlderThanTwoDaysWarns$'
mutate "the settings line hides a failed try" internal/health/health.go \
  's.replace("\tcase len(f.SettingsFailing) \x3e 0:", "\tcase false:")' $health -run '^TestTheSettingsLineNamesTheSettingsThatFailedAndNothingElse$'
mutate "System health reads the daily check of the chain from nowhere" internal/app/health.go \
  's.replace("\t\tf.AuditChecked, f.AuditCheckAt, f.AuditCheckOK = true, checked.At, checked.Result == audit.ResultSuccess\n", "")' $app -run '^TestAFailedChainCheckIsAProblemOnSystemHealthUntilACheckPasses$'
mutate "the settings line shows the reason of a failed try" internal/config/probe.go \
  's.replace("names = append(names, prefix+w.Setting)", "names = append(names, w.Message)")' $app -run '^TestASettingThatFailedAtStartShowsOnSystemHealthByNameOnly$'
mutate "a contact for security reports may hold a space" internal/settings/security_contact.go \
  's.replace(" || strings.ContainsFunc(contact, isBreakOrSpace)", "")' ./internal/settings/ -run '^TestAContactThatIsNotOneMailOrHTTPSAddressIsRefused$'
mutate "a contact for security reports may be a plain http address" internal/settings/security_contact.go \
  's.replace("\tcase \"https\":", "\tcase \"https\", \"http\":")' ./internal/settings/ -run '^TestAContactThatIsNotOneMailOrHTTPSAddressIsRefused$'
mutate "a mail contact for security reports may carry a query" internal/settings/security_contact.go \
  's.replace(" \x26\x26\n\t\tu.RawQuery == \"\"", " \x26\x26\n\t\ttrue")' ./internal/settings/ -run '^TestAContactThatIsNotOneMailOrHTTPSAddressIsRefused$'
mutate "the general settings take any contact for security reports" internal/settings/sections.go \
  's.replace("\tif !SecurityContactValid(g.SecurityContact) {", "\tif false \x26\x26 !SecurityContactValid(g.SecurityContact) {")' $app -run '^TestAContactForSecurityReportsThatIsNotOneAddressIsRefused$'
mutate "security.txt serves a contact that did not pass the check" internal/httpapi/handlers_security_txt.go \
  's.replace("if contact == \"\" || !settings.SecurityContactValid(contact) {", "if contact == \"\" || false \x26\x26 !settings.SecurityContactValid(contact) {")' $app -run '^TestAContactStoredPastTheSettingsRouteAddsNoLineOfItsOwn$'
mutate "security.txt expires a year or more ahead" internal/httpapi/handlers_security_txt.go \
  's.replace("securityTxtExpiresAfter = 180 * 24 * time.Hour", "securityTxtExpiresAfter = 400 * 24 * time.Hour")' $httpapi -run '^TestSecurityTextExpiresLessThanAYearAheadAndIsTheSameAllDay$'
mutate "security.txt names a canonical address on plain http" internal/httpapi/handlers_security_txt.go \
  's.replace("\tif strings.HasPrefix(origin, \"https://\") {", "\tif origin != \"\" {")' $httpapi -run '^TestSecurityTextNamesNoCanonicalAddressOnPlainHTTP$'
mutate "the address for security reports changes without a fresh login" internal/httpapi/handlers_console.go \
  's.replace("if r.PathValue(\"section\") == settings.SectionGeneral \x26\x26 !s.securityContactMayChange(w, r, body) {", "if false \x26\x26 r.PathValue(\"section\") == settings.SectionGeneral {")' $app -run '^TestChangingTheAddressForSecurityReportsNeedsAFreshLogin$'
mutate "an old login may change the address for security reports" internal/httpapi/handlers_security_txt.go \
  's.replace("time.Since(p.ConfirmedAt) \x3c= identity.ReauthWindow", "time.Since(p.ConfirmedAt) \x3c= 1000*identity.ReauthWindow")' $app -run '^TestChangingTheAddressForSecurityReportsNeedsAFreshLogin$'
mutate "the rest of the general section needs a fresh login too" internal/httpapi/handlers_security_txt.go \
  's.replace("if in.SecurityContact == a.General.SecurityContact ||", "if in.SecurityContact == a.General.SecurityContact+\" \" ||")' $app -run '^TestChangingTheAddressForSecurityReportsNeedsAFreshLogin$'
mutate "one address cannot fail often enough to raise the alert" internal/httpapi/login_limits.go \
  's.replace("loginTriesPerAddress = 50", "loginTriesPerAddress = 49")' $httpapi -run '^TestOneAddressCanReachTheAlertForFailedLogins$'
# Spec 114, wave LV1: when someone leaves, the people who run a space hear of the pages nobody
# can open and recover them, an administrator hands over what the person owned, and accounts
# disabled long ago are a reminder.
mutate "disabling the last person on a restriction tells nobody" internal/notify/fanout.go \
  's.replace("\t\t\"user.disabled\":         s.onPersonLeft,\n", "")' $app -run '^TestTheAdministratorsOfASpaceHearWhenARestrictedPageHasNobodyLeft$'
mutate "an account that ends tells nobody" internal/notify/fanout.go \
  's.replace("\t\t\"user.expired\":          s.onPersonLeft,\n", "")' $app -run '^TestEndingOrAnonymisingTheLastPersonAlsoTells$'
mutate "anonymising the last person tells nobody" internal/notify/fanout.go \
  's.replace("\t\t\"user.anonymised\":       s.onPersonLeft,\n", "")' $app -run '^TestEndingOrAnonymisingTheLastPersonAlsoTells$'
mutate "a group on a restriction no longer counts as someone" internal/permissions/orphaned.go \
  's.replace("AND (other.subject_type <> \x27user\x27 OR u.status = \x27active\x27))", "AND (u.status = \x27active\x27))")' $app -run '^TestNobodyIsToldWhileSomeoneIsStillOnTheRestriction$'
mutate "someone disabled still counts on a restriction" internal/permissions/orphaned.go \
  's.replace("AND (other.subject_type <> \x27user\x27 OR u.status = \x27active\x27))", "AND (other.subject_type <> \x27user\x27 OR u.id IS NOT NULL))")' $app -run '^TestTheAdministratorsOfASpaceHearWhenARestrictedPageHasNobodyLeft$'
mutate "one leave reaches a person once, whatever the spaces" internal/notify/leaving.go \
  's.replace("Event: uuid.NewSHA1(event, left.SpaceID[:]), Data: map[string]any{\"pages\": left.Pages}}", "Event: event, Data: map[string]any{\"pages\": left.Pages}}")' $app -run '^TestOneLeaverWithPagesInTwoSpacesGivesARowPerSpace$'
mutate "a page someone can still open is recovered" internal/permissions/orphaned.go \
  's.replace("if !empty[heldRestriction{page.ID, \"view\"}] {", "if false {")' $app -run '^TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover$'
mutate "a restriction above that still has people on it is opened" internal/permissions/orphaned.go \
  's.replace("case !person.matchesAny(level.Subjects):", "case !person.matchesAny(level.Subjects) \x26\x26 false:")' $app -run '^TestARestrictionAboveThatStillHasSomeoneIsNeverOpened$'
mutate "an edit restriction that still has people on it is widened" internal/permissions/orphaned.go \
  's.replace("if edit := (heldRestriction{page.ID, \"edit\"}); empty[edit] {", "if edit := (heldRestriction{page.ID, \"edit\"}); true {")' $app -run '^TestARestrictionAboveThatStillHasSomeoneIsNeverOpened$'
mutate "a page of another space is recovered through a space one runs" internal/permissions/orphaned.go \
  's.replace("if space.ID != spaceID {", "if space.ID != spaceID \x26\x26 false {")' $app -run '^TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover$'
mutate "someone who does not run the space recovers a page" internal/permissions/orphaned.go \
  's.replace("if err := s.RequireSpace(ctx, tx, c.UserID, spaceID, SpaceAdminister); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover$'
mutate "someone who does not run the space lists the pages nobody can open" internal/permissions/orphaned.go \
  's.replace("if err := s.RequireSpace(ctx, s.pool, c.UserID, spaceID, SpaceAdminister); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestRecoveringAnOrphanedPageIsRefusedWhenItIsNotTheirsToRecover$'
mutate "a hand-over moves pages the receiver cannot see" internal/pages/handover.go \
  's.replace("AND p.id IN (SELECT v.page_id FROM perm_visible_pages($2, $4) v)", "AND ($4::uuid[] IS NULL OR true)")' $app -run '^TestAnAdministratorHandsOverThePagesOfSomeoneWhoLeft$'
mutate "a hand-over makes the pages look changed" internal/pages/handover.go \
  's.replace("UPDATE pages SET owner_id = $2 WHERE", "UPDATE pages SET owner_id = $2, updated_at = now() WHERE")' $app -run '^TestAnAdministratorHandsOverThePagesOfSomeoneWhoLeft$'
mutate "a hand-over is audited in no space" internal/pages/handover.go \
  's.replace("from.String(), space.String(),", "from.String(), \"\",")' $app -run '^TestAnAdministratorHandsOverThePagesOfSomeoneWhoLeft$'
mutate "pages are handed over to a guest" internal/pages/handover.go \
  's.replace("if !receiver.Active || receiver.Type != identity.TypeMember {", "if !receiver.Active {")' $app -run '^TestAHandOverIsRefusedToSomeoneWhoCannotTakeIt$'
mutate "pages are handed over to someone disabled" internal/pages/handover.go \
  's.replace("if !receiver.Active || receiver.Type != identity.TypeMember {", "if receiver.Type != identity.TypeMember {")' $app -run '^TestAHandOverIsRefusedToSomeoneWhoCannotTakeIt$'
mutate "a hand-over moves the own pages of templates" internal/pages/handover.go \
  's.replace(" AND p.kind <> \x27template\x27`", "`")' $app -run '^TestThePagesOwnedAreThePagesAHandOverMoves$'
mutate "the pages owned count the own pages of templates" internal/identity/lifecycle.go \
  's.replace("AND p.status = \x27published\x27\n\t\t\t\tAND p.kind <> \x27template\x27)`", "AND p.status = \x27published\x27)`")' $app -run '^TestThePagesOwnedAreThePagesAHandOverMoves$'
mutate "enabling an account keeps the date it was disabled" internal/db/migrations/0094_disabled_at.sql \
  's.replace("        NEW.disabled_at := NULL;\n", "        NULL;\n")' $app -run '^TestTheDateOfDisablingFollowsTheStatus$'
mutate "disabling again moves the date someone left" internal/db/migrations/0094_disabled_at.sql \
  's.replace("ELSIF TG_OP = \x27INSERT\x27 OR OLD.status <> \x27disabled\x27 THEN", "ELSIF true THEN")' $app -run '^TestTheDateOfDisablingFollowsTheStatus$'
mutate "a service account is reminded of as someone who left" internal/identity/users.go \
  's.replace(" AND u.type IN (\x27member\x27, \x27guest\x27))`", ")`")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "an anonymised account is reminded of as someone who left" internal/identity/users.go \
  's.replace("(u.status = \x27disabled\x27 AND u.anonymised_at IS NULL AND", "(u.status = \x27disabled\x27 AND")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "an account is left long ago too soon" internal/identity/users.go \
  's.replace("const LeftLongAgoDays = 90", "const LeftLongAgoDays = 80")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "the list of people ignores how long ago they left" internal/identity/users.go \
  's.replace("AND ($13 = 0 OR (", "AND ($13 = $13 OR (")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "a negative number of days since someone left is taken" internal/identity/users.go \
  's.replace("if f.LeftDays < 0 {", "if false {")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "the attention list forgets accounts disabled long ago" internal/httpapi/handlers_console.go \
  's.replace("\tif left > 0 {\n", "\tif false {\n")' $app -run '^TestAccountsDisabledLongAgoAreCountedAndListed$'
mutate "a page nobody can open links to the page itself" internal/notify/render.go \
  's.replace("if i.Type == TypeRestrictionOrphaned && i.SpaceKey != \"\" {", "if false {")' ./internal/notify/ -run '^TestAPageNobodyCanOpenLinksToTheContentOfItsSpace$'
mutate "a row of many pages nobody can open says one" internal/notify/render.go \
  's.replace("if pages := orphanedCount(i); pages > 1 {", "if pages := orphanedCount(i); pages > 99 {")' ./internal/notify/ -run '^TestAPageNobodyCanOpenIsNamedByItsSpaceAndCounted$'
mutate_web "the search for a name ends at a quote in it" src/views/name-search.ts \
  's.replace("name.replaceAll(\x27\"\x27, \x27 \x27)", "name")' src/views/name-search.test.ts
mutate_web "the search for a name in comments searches everything" src/views/name-search.ts \
  's.replace("if (place === \x27comment\x27) query.set(\x27kind\x27, \x27comment\x27);", "")' src/views/name-search.test.ts
mutate_web "a page nobody can open sends the person to the page itself" src/components/notifications.tsx \
  's.replace("if (n.type === \x27restriction_orphaned\x27 && n.space_key)", "if (false)")' src/components/together.test.ts
# Spec 117, wave IP1: signing in only through the identity provider.
mutate "a password opens an account the rule closes" internal/identity/identity.go \
  's.replace("\tcase closed:\n\t\treason = CodeProviderOnly\n", "\tcase closed \x26\x26 false:\n\t\treason = CodeProviderOnly\n")' $app -run '^TestAPasswordNoLongerOpensAProviderAccountWhileTheRuleHolds$'
mutate "a second step begun before the rule opens a session after it" internal/identity/identity.go \
  's.replace("\tif in.Method != MethodProvider {\n\t\tclosed, err := s.closedByRule(ctx, tx, in.UserID)", "\tif false {\n\t\tclosed, err := s.closedByRule(ctx, tx, in.UserID)")' $app -run '^TestASecondStepBegunBeforeTheRuleCannotFinishAfterIt$'
mutate "the rule turns on without a break-glass account" internal/identity/provider_only.go \
  's.replace("\tif !ok {\n\t\treturn apperr.Conflict(\"no_break_glass\"", "\tif !ok \x26\x26 false {\n\t\treturn apperr.Conflict(\"no_break_glass\"")' $app -run '^TestTheRuleNeedsALocalSystemAdministratorWhoCanSignIn$'
mutate "a break-glass account may end on a date" internal/identity/provider_only.go \
  's.replace("\t\t  AND u.expires_at IS NULL\n", "\n")' $app -run '^TestTheRuleNeedsALocalSystemAdministratorWhoCanSignIn$'
mutate "the last break-glass account can be disabled while the rule holds" internal/identity/provider_only.go \
  's.replace("\tif !ok {\n\t\treturn apperr.Conflict(\"last_break_glass\"", "\tif !ok \x26\x26 false {\n\t\treturn apperr.Conflict(\"last_break_glass\"")' $app -run '^TestTheLastLocalSystemAdministratorStaysWhileTheRuleHolds$'
mutate "turning the rule on keeps the sessions a password opened" internal/identity/provider_only.go \
  's.replace("AND u.source <> \x27local\x27 AND s.method IS DISTINCT FROM $1", "AND u.source <> \x27local\x27 AND s.method IS DISTINCT FROM $1 AND false")' $app -run '^TestAPasswordNoLongerOpensAProviderAccountWhileTheRuleHolds$'
mutate "a token of a provider account never rests" internal/identity/tokens.go \
  's.replace("\tif rests {\n\t\treturn ErrNoSession\n", "\tif rests \x26\x26 false {\n\t\treturn ErrNoSession\n")' $app -run '^TestATokenOfAProviderAccountRestsThirtyDaysAfterItsLastProviderLogin$'
mutate "a token rests however recent the login through the provider" internal/identity/provider_only.go \
  's.replace("\treturn !recent, err\n", "\treturn true, err\n")' $app -run '^TestATokenOfAProviderAccountRestsThirtyDaysAfterItsLastProviderLogin$'
mutate "an app connection of a provider account never rests" internal/assistants/grants.go \
  's.replace("\tif rests {\n\t\treturn identity.ErrNoSession\n", "\tif rests \x26\x26 false {\n\t\treturn identity.ErrNoSession\n")' $app -run '^TestAnAppConnectionOfAProviderAccountRestsThirtyDaysAfterItsLastProviderLogin$'
mutate "a passkey can be added while the rule holds" internal/identity/passkeys.go \
  's.replace("if err := s.refuseWhileProviderOnly(ctx, c.UserID); err != nil {", "if err := error(nil); err != nil {", 1)' $app -run '^TestPasskeysOfAProviderAccountRestWhileTheRuleHolds$'
mutate "a fresh login at the provider is a second factor without the rule" internal/identity/tokens.go \
  's.replace("\t\tif closed {\n\t\t\treturn nil\n\t\t}\n", "\t\tif closed || true {\n\t\t\treturn nil\n\t\t}\n")' $app -run '^TestAFreshProviderLoginIsTheSecondFactorOnlyWhileTheRuleHolds$'
mutate "the rule is turned off without a confirmation" internal/settings/login.go \
  's.replace("if stored.(*Login).ProviderOnly \x26\x26 !l.ProviderOnly \x26\x26 !c.Confirmed {", "if false {")' $app -run '^TestLettingProviderAccountsInAnotherWayAgainIsAConfirmedChange$'
mutate "the rule turns on without a provider" internal/httpapi/handlers_provider_only.go \
  's.replace("if l.ProviderOnly || (!l.ShowPassword \x26\x26 !l.ShowPasskeys) {", "if false {")' $app -run '^TestTheRuleAndAPageWithOnlyTheProviderNeedAProvider$'
mutate "the login page shows a way the administrator hid" internal/httpapi/handlers_identity.go \
  's.replace("out := map[string]any{\"password\": login.ShowPassword,", "out := map[string]any{\"password\": true,")' $app -run '^TestTheLoginPageShowsTheWaysTheAdministratorChose$'
mutate "a logout token with a nonce ends sessions" internal/sso/logout.go \
  's.replace("\tcase c.Nonce != nil:\n", "\tcase false:\n")' $app -run '^TestABackChannelLogoutRefusesATokenThatDoesNotHold$'
mutate "a logout token without the event ends sessions" internal/sso/logout.go \
  's.replace("\tcase !isLogout:\n", "\tcase !isLogout \x26\x26 false:\n")' $app -run '^TestABackChannelLogoutRefusesATokenThatDoesNotHold$'
mutate "a logout ends sessions opened after its token" internal/identity/provider_only.go \
  's.replace("\"DELETE FROM sessions WHERE user_id = $1 AND created_at <= $2\"", "\"DELETE FROM sessions WHERE user_id = $1 AND $2::timestamptz IS NOT NULL\"")' $app -run '^TestABackChannelLogoutEndsTheSessionsItNames$'
mutate "a logout by sid ends every session with that sid" internal/identity/provider_only.go \
  's.replace("AND ($4::uuid IS NULL OR user_id = $4)`, out.SID", "AND ($4::uuid IS NULL OR $4::uuid IS NOT NULL)`, out.SID")' $app -run '^TestABackChannelLogoutBySidAndSubjectEndsOnlyThatPersonsSession$'
mutate "the groups of the provider are not marked" internal/permissions/access.go \
  's.replace("COALESCE(u.display_name, gr.name, \x27\x27), COALESCE(gr.source, \x27\x27)", "COALESCE(u.display_name, gr.name, \x27\x27), \x27\x27")' $app -run '^TestGroupsOfTheProviderThatHoldGlobalPermissionsAreMarked$'
mutate "a new password may hold the names of the site" internal/identity/lifecycle.go \
  's.replace("\t\tnames = append(names, words...)\n", "\t\t_ = words\n")' ./internal/identity/ -run '^TestANewPasswordCannotHoldTheNamesOfTheSiteOrTheDomain$'
mutate "a new password may hold the domain of the address" internal/identity/lifecycle.go \
  's.replace("\t\tparts = append(parts, labels[:len(labels)-1]...)\n", "\t\t_ = labels\n")' ./internal/identity/ -run '^TestANewPasswordCannotHoldTheNamesOfTheSiteOrTheDomain$'
mutate "a session outlives the absolute limit in force" internal/identity/identity.go \
  's.replace("return !now.Before(expires) || !now.Before(created.Add(s.maxAge))", "return !now.Before(expires)")' ./internal/identity/ -run '^TestASessionEndsAtTheAbsoluteLimitInForceCountedFromItsStart$'
mutate "a session lasts 7 days by default" internal/config/config.go \
  's.replace("const DefaultSessionMaxAge = 8 * time.Hour", "const DefaultSessionMaxAge = 7 * 24 * time.Hour")' $cfgpkg -run '^TestASessionEndsEightHoursAfterItStartedUnlessTheOperatorSaysOtherwise$'
mutate "a longer idle time alone stops the server" internal/config/config.go \
  's.replace("\t\tc.SessionMaxAge = c.SessionIdleTimeout\n", "\t\t_ = c.SessionIdleTimeout\n")' $cfgpkg -run '^TestASessionEndsEightHoursAfterItStartedUnlessTheOperatorSaysOtherwise$'

# Spec 118, wave CS2a: the worker in Go, its row, and what the console shows of it.
worker=./internal/worker/
mutate "the application role writes a worker row" internal/db/db.go \
  's.replace("\"REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON ops.workers FROM \" + ident,", "\"SELECT 1 WHERE false\",")' $worker -run '^TestTheApplicationRoleCannotWriteAWorkerRow$'
mutate "a worker silent for minutes is live" internal/worker/report.go \
  's.replace("seen_at > now() - make_interval(secs => $1), log_level", "seen_at > now() - make_interval(secs => $1 * 100), log_level")' $worker -run '^TestTheBeatUsesTheDatabaseClock$'
mutate "the row of a worker gone a week stays" internal/worker/report.go \
  's.replace("DELETE FROM ops.workers WHERE seen_at < now() - make_interval(secs => $11) AND id <> $1)", "DELETE FROM ops.workers WHERE false AND id <> $1 AND $11 > 0)")' $worker -run '^TestARowOfAWeekIsRemovedAndSettingsAreKept$'
mutate "a beat without settings forgets them" internal/worker/report.go \
  's.replace("settings = COALESCE(EXCLUDED.settings, ops.workers.settings)", "settings = EXCLUDED.settings")' $worker -run '^TestARowOfAWeekIsRemovedAndSettingsAreKept$'
mutate "a worker without the key may back up" internal/worker/platform.go \
  's.replace("if h.Key \x26\x26 h.Owner {", "if h.Owner {")' $worker -run '^TestCapabilitiesFollowWhatTheWorkerHolds$'
mutate "the events check runs every round" internal/worker/loop.go \
  's.replace("now.Sub(l.eventsAt) < EventsCheckEvery", "now.Sub(l.eventsAt) < 0")' $worker -run '^TestTheEventsCheckRunsHourly$'
mutate "a failed backup on the own interval is tried again at once" internal/worker/loop.go \
  's.replace("l.retryAt = now.Add(l.Interval)", "l.retryAt = now")' $worker -run '^TestWithoutTheConsoleTheWorkerBacksUpOnItsOwnInterval$'
mutate "the console's keep is forgotten" internal/worker/loop.go \
  's.replace("\t\tl.Keep = order.Keep\n", "")' $worker -run '^TestTheConsolesKeepHoldsWhileTheConsoleCannotAnswer$'
mutate "a backup sits beside its key" internal/worker/backup.go \
  's.replace("err == nil \x26\x26 os.SameFile(keyDir, target)", "err == nil \x26\x26 !os.SameFile(keyDir, keyDir)")' $worker -run '^TestABackupRefusesWithoutAKeyOrWithTheKeyBesideIt$'
mutate "a backup that failed halfway stays" internal/worker/backup.go \
  's.replace("\t\t\t\t_ = os.RemoveAll(work)", "\t\t\t\t_ = work")' $worker -run '^TestAFailedBackupLeavesNoFolder$'
mutate "the owner's password goes on the command line" internal/worker/backup.go \
  's.replace("\"--dbname=\" + address}}", "\"--dbname=\" + b.OwnerURL + address[:0]}}")' $worker -run '^TestTheBackupWritesTheFilesOfTheShell$'
mutate "the prune goes below the held floor" internal/worker/backup.go \
  's.replace("kept := max(keep, floor)", "kept := max(keep, floor*0)")' $worker -run '^TestThePruneKeepsTheHeldFloor$'
mutate "a breach of the event log is fine" internal/health/health.go \
  's.replace("case f.EventsBreach != \"\":", "case false:")' $health -run '^TestABreachOfTheEventLogIsAProblemOnTheWorkLine$'
mutate "the health facts leave out the events check" internal/app/health.go \
  's.replace("f.EventsBreach = breach", "f.EventsBreach = breach[:0]")' $app -run '^TestABreachOfTheEventLogShowsOnSystemHealth$'
mutate "a worker gone long ago shows as an earlier release" internal/app/workers.go \
  's.replace("if seen != nil \x26\x26 seen.Recent {", "if seen != nil {")' $app -run '^TestAWorkerOfAnEarlierReleaseShowsFromItsOldRow$'
mutate "the oldest live worker decides the platform" internal/app/workers.go \
  's.replace("\t\tout.Platform = w.Platform\n", "\t\tif out.Live == 1 {\n\t\t\tout.Platform = w.Platform\n\t\t}\n")' $app -run '^TestTheUpgradePageListsTheWorkers$'
mutate "a member reads the workers" internal/httpapi/handlers_installation.go \
  's.replace("r.HandleFunc(\"GET /api/v1/admin/workers\", read,", "r.HandleFunc(\"GET /api/v1/admin/workers\", Permission(identity.PermUseProduct),")' $app -run '^TestTheWorkersAreReadByAdministratorsOnly$'
mutate "the worker ignores a log level for itself" cmd/kenwerk/worker_run.go \
  's.replace("rt.Log.LevelFor(d.id.String(), now)", "rt.Log.LevelFor(\"\", now)")' ./cmd/kenwerk/ -run '^TestTheWorkerFollowsTheLogLevelForAWhile$'
# Wave AU1 (spec 121): dragging a step, the history behind Undo and Redo, and zooming the canvas.
mutate_web "a step dropped lower lands one place too late" src/views/rule-chain/chain-moves.ts \
  's.replace("slot - size : Math.min(slot, from)", "slot : Math.min(slot, from)")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a step may be dropped above the trigger" src/views/rule-chain/chain-model.ts \
  's.replace("if (card.kind !== \x27trigger\x27) return \x27above_trigger\x27;", "")' src/views/rule-chain/chain-moves.test.ts
mutate_web "the trigger may be dragged" src/views/rule-chain/chain-moves.ts \
  's.replace("if (!card || card.kind === \x27trigger\x27) return \x27trigger_stays\x27;\n  if (!Number.isInteger(slot)", "if (!card) return \x27trigger_stays\x27;\n  if (!Number.isInteger(slot)")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a condition may be dropped among the actions" src/views/rule-chain/chain-model.ts \
  's.replace("if (rank < phase) return \x27wrong_group\x27;", "")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a place after the last card is no place" src/views/rule-chain/chain-moves.ts \
  's.replace("slot < 0 || slot > chain.cards.length) return \x27nowhere\x27;", "slot < 0) return \x27nowhere\x27;")' src/views/rule-chain/chain-moves.test.ts
mutate_web "dropping a step where it was counts as a move" src/views/rule-chain/chain-moves.ts \
  's.replace("if (arrangementId(arranged.cards) === arrangementId(chain.cards)) return", "if (false) return")' src/views/rule-chain/chain-moves.test.ts
mutate_web "the slot under the pointer counts the card it is in the middle of" src/views/rule-chain/chain-moves.ts \
  's.replace("middle < pointer", "middle <= pointer")' src/views/rule-chain/chain-moves.test.ts
# Spec 121, wave AU5: the arm of a For each step on the screen (PLT-137, PLT-138).
mutate_web "a step may be dropped into an arm with no For each step above it" src/views/rule-chain/chain-moves.ts \
  's.replace("if (arm === undefined) return \x27wrong_group\x27;", "")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a For each step may be dropped into an arm" src/views/rule-chain/chain-moves.ts \
  's.replace("if (isForEach(card)) return \x27for_each_in_arm\x27;", "")' src/views/rule-chain/chain-moves.test.ts
mutate_web "Find pages may be dropped into an arm" src/views/rule-chain/chain-moves.ts \
  's.replace("ARM_FORBIDDEN_ACTIONS.includes(card.action.type)", "false")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a For each step is moved without its arm" src/views/rule-chain/chain-model.ts \
  's.replace("const stop = chain.cards.findIndex((c, i) => i > index \x26\x26 armOf(c) !== card.key);", "const stop = index + 1;")' src/views/rule-chain/chain-moves.test.ts
mutate_web "the arm a step would join counts the step itself" src/views/rule-chain/chain-moves.ts \
  's.replace("return armBefore(rest, landingIndex(from, slot, size));", "return armBefore(chain.cards, slot);")' src/views/rule-chain/chain-moves.test.ts
mutate_web "the pointer at the end of an arm does not choose between the arm and the line" src/views/rule-chain/chain-moves.ts \
  's.replace("return beside === \x27arm\x27 ? \x27arm\x27 : \x27top\x27;", "return \x27top\x27;")' src/views/rule-chain/chain-moves.test.ts
mutate_web "Move down cannot take a step out of an arm" src/views/rule-chain/chain-moves.ts \
  's.replace("const DEPTHS: Depth[] = [\x27arm\x27, \x27top\x27];", "const DEPTHS: Depth[] = [\x27top\x27];")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a step that is put into an arm does not join it" src/views/rule-chain/chain-moves.ts \
  's.replace("(i === 0 ? inArm(c, arm) : c)", "c")' src/views/rule-chain/chain-moves.test.ts
mutate_web "a step of an arm is saved among the conditions of the rule" src/views/rule-chain/chain-model.ts \
  's.replace("const top = chain.cards.filter((card) => !isInArm(card));", "const top = chain.cards;")' src/views/rule-chain/chain-model.test.ts
mutate_web "a For each step may be added inside an arm" src/views/rule-chain/chain-model.ts \
  's.replace("!(kind === \x27for_each\x27 \x26\x26 depth === \x27arm\x27) \x26\x26", "")' src/views/rule-chain/chain-model.test.ts
mutate_web "a step added below a For each step goes into its arm" src/views/rule-chain/chain-model.ts \
  's.replace("const at = blockEnd(chain, index);\n  return isInArm", "const at = index + 1;\n  return isInArm")' src/views/rule-chain/chain-model.test.ts
mutate_web "a copy of a For each step joins the arm of the original" src/views/rule-chain/chain-model.ts \
  's.replace("{ ...copy, arm: keys.get(arm) ?? arm }", "{ ...copy, arm }")' src/views/rule-chain/chain-model.test.ts
mutate_web "Undo puts a step back where no rule can have it" src/views/rule-chain/chain-model.ts \
  's.replace("return orderRefusal(restored.cards) === null ? restored : chain;", "return restored;")' src/views/rule-chain/chain-model.test.ts
mutate_web "a problem of a step in an arm is shown on another step" src/views/rule-chain/chain-model.ts \
  's.replace("? [inArm(\x27action\x27)[inside]]", "? [inArm(\x27action\x27)[0]]")' src/views/rule-chain/chain-model.test.ts
mutate_web "a problem of an arm with no such card is lost" src/views/rule-chain/chain-model.ts \
  's.replace("return found.some((i) => i !== undefined) ? found : [ownerIndex];", "return found;")' src/views/rule-chain/chain-model.test.ts
mutate_web "a step of an arm is named by its place at the top" src/views/rule-chain/chain-model.ts \
  's.replace("/${place}`;", "/0`;")' src/views/rule-chain/chain-model.test.ts
mutate_web "the values of a condition in an arm are those of the rule" src/views/rule-chain/chain-model.ts \
  's.replace("if (arm === undefined) return \x27conditions\x27;", "return \x27conditions\x27;")' src/views/rule-chain/chain-model.test.ts
mutate_web "choosing a type takes a step out of its arm" src/views/rule-chain/chain-types.ts \
  's.replace("return arm === undefined || made.kind === \x27trigger\x27 ? made : { ...made, arm };", "return made;")' src/views/rule-chain/chain-types.test.ts
mutate_web "a set of pages not changed for no months is complete" src/views/rule-chain/sentences.ts \
  's.replace("if (!INACTIVE_MONTHS.includes(months)) return needs(\x27months\x27);", "")' src/views/rule-chain/sentences.test.ts
mutate_web "a For each step acts on the pages a Find pages step found" src/views/rule-chain/sentences.ts \
  's.replace("[\x27find_pages\x27, \x27for_each\x27,", "[\x27find_pages\x27,")' src/views/rule-chain/sentences.test.ts
mutate_web "Undo does not say that a step was added" src/views/rule-chain/chain-model.ts \
  's.replace("if (added) return { kind: \x27added\x27, card: added };", "")' src/views/rule-chain/chain-model.test.ts
mutate_web "Undo does not say that a step was removed" src/views/rule-chain/chain-model.ts \
  's.replace("if (removed) return { kind: \x27removed\x27, card: removed };", "")' src/views/rule-chain/chain-model.test.ts
mutate_web "the history keeps more than 100 states" src/views/rule-chain/draft-history.ts \
  's.replace("export const HISTORY_LIMIT = 100;", "export const HISTORY_LIMIT = 1000;")' src/views/rule-chain/draft-history.test.ts
mutate_web "the history keeps one state too many" src/views/rule-chain/draft-history.ts \
  's.replace("const past = [...line.past, line.present].slice(-HISTORY_LIMIT);", "const past = [...line.past, line.present].slice(-HISTORY_LIMIT - 1);")' src/views/rule-chain/draft-history.test.ts
mutate_web "every keystroke is a change of its own" src/views/rule-chain/draft-history.ts \
  's.replace("if (field !== null \x26\x26 field === line.field) {", "if (false) {")' src/views/rule-chain/draft-history.test.ts
mutate_web "a new change keeps what could be redone" src/views/rule-chain/draft-history.ts \
  's.replace("return { past, present: next, future: [], field };", "return { past, present: next, future: line.future, field };")' src/views/rule-chain/draft-history.test.ts
mutate_web "leaving a field does not end its run of keystrokes" src/views/rule-chain/draft-history.ts \
  's.replace("return line.field === null ? line : { ...line, field: null };", "return line;")' src/views/rule-chain/draft-history.test.ts
mutate_web "Undo with nothing to undo empties the draft" src/views/rule-chain/draft-history.ts \
  's.replace("if (previous === undefined) return line;", "")' src/views/rule-chain/draft-history.test.ts
mutate_web "Redo does not put the present state back in the past" src/views/rule-chain/draft-history.ts \
  's.replace("past: [...line.past, line.present].slice(-HISTORY_LIMIT),\n    present: next,", "past: line.past,\n    present: next,")' src/views/rule-chain/draft-history.test.ts
mutate_web "the zoom goes above 200 percent" src/components/zoom.ts \
  's.replace("export const ZOOM_MAX = 200;", "export const ZOOM_MAX = 250;")' src/components/zoom.test.ts
mutate_web "the zoom goes below 20 percent" src/components/zoom.ts \
  's.replace("export const ZOOM_MIN = 20;", "export const ZOOM_MIN = 10;")' src/components/zoom.test.ts
mutate_web "a zoom between two steps is cut down" src/components/zoom.ts \
  's.replace("Math.round(value / ZOOM_STEP) * ZOOM_STEP", "Math.floor(value / ZOOM_STEP) * ZOOM_STEP")' src/components/zoom.test.ts
mutate_web "the wheel zooms the wrong way" src/components/zoom.ts \
  's.replace("const total = carry - pixelsOf(turn);", "const total = carry + pixelsOf(turn);")' src/components/zoom.test.ts
mutate_web "a pinch on a touchpad is as slow as a wheel" src/components/zoom.ts \
  's.replace("const unit = turn.ctrlKey ? PINCH_STEP_PX : WHEEL_STEP_PX;", "const unit = WHEEL_STEP_PX;")' src/components/zoom.test.ts
mutate_web "what is left of a turn of the wheel is lost" src/components/zoom.ts \
  's.replace("return { steps, carry: total - steps * unit };", "return { steps, carry: 0 };")' src/components/zoom.test.ts
mutate_web "a line of the wheel is worth one pixel" src/components/zoom.ts \
  's.replace("if (deltaMode === 1) return deltaY * LINE_PX;", "if (deltaMode === 1) return deltaY;")' src/components/zoom.test.ts
mutate_web "a pinch zooms by the distance, not the ratio" src/components/zoom.ts \
  's.replace("return clampZoom((startZoom * distance) / startDistance);", "return clampZoom(startZoom + distance - startDistance);")' src/components/zoom.test.ts
mutate_web "the point under the pointer moves while zooming" src/components/zoom.ts \
  's.replace("return ((offset + pointer) / from) * to - pointer;", "return ((offset + pointer) / from) * to;")' src/components/zoom.test.ts
mutate_web "Fit enlarges a short chain" src/components/zoom.ts \
  's.replace("return Math.min(Math.max(floored, ZOOM_MIN), FIT_MAX);", "return Math.max(floored, ZOOM_MIN);")' src/components/zoom.test.ts
mutate_web "Fit puts a chain that fits exactly one step lower" src/components/zoom.ts \
  's.replace("Math.floor((percent + FIT_ROUNDING) / ZOOM_STEP)", "Math.floor(percent / ZOOM_STEP)")' src/components/zoom.test.ts
mutate_web "Fit measures a zoomed chain as if it were at 100 percent" src/components/zoom.ts \
  's.replace("const natural = { width: chain.width / unit, height: chain.height / unit };", "const natural = chain;")' src/components/zoom.test.ts

# Spec 120, wave CS6: the worker on Kubernetes, LXC and the packages.
mutate "the LXC server holds the owner of the tables" deploy/install-lxc.sh \
  's.replace("KENWERK_MIGRATE_ON_START=false\nENV\nchgrp kenwerk", "KENWERK_MIGRATE_DATABASE_URL=postgres://kenwerk_owner:$owner@$database\nENV\nchgrp kenwerk")' $app -run '^TestOnlyTheWorkerHoldsTheOwnerUnderSystemd$'
mutate "the server's unit reads the worker's file" deploy/systemd/kenwerk.service \
  's.replace("EnvironmentFile=/etc/kenwerk/kenwerk.env\n", "EnvironmentFile=/etc/kenwerk/kenwerk.env\nEnvironmentFile=/etc/kenwerk/worker.env\n")' $app -run '^TestTheServersUnitHoldsNoOwnerUnderSystemd$'
mutate "the package turns the worker on by itself" deploy/packaging/postinstall.sh \
  's.replace("systemctl try-restart kenwerk-worker.service", "systemctl enable --now kenwerk-worker.service")' $app -run '^TestThePackageNeverStartsTheWorkerByItself$'
mutate "the chart's server mounts the owner of the tables" deploy/helm/kenwerk/templates/_helpers.tpl \
  's.replace("            - { key: master-key, path: master-key }\n", "            - { key: master-key, path: master-key }\n            - { key: migrate-database-url, path: migrate-database-url }\n")' $app -run '^TestOnlyTheWorkerHoldsTheOwnerOnKubernetes$'
mutate "a worker that is not root gives its backups away" internal/worker/owner_linux.go \
  's.replace("\tif euid != 0 {\n\t\treturn nil\n\t}\n", "")' $worker -run '^(TestAWorkerThatIsNotRootKeepsItsBackup|TestAWorkerThatIsNotRootLeavesABackupInRootsFolderAlone)$'
mutate "a worker whose master.key comes from a Secret offers a restore" internal/worker/platform.go \
  's.replace("if !h.MasterKeyElsewhere {", "if true {")' $worker -run '^TestNoRestoreWhereTheKeyIsNotInTheDataFolder$'
mutate "the missing key names Compose on every platform" internal/worker/backup.go \
  's.replace("if advice, ok := missingKey[platform]; ok {", "if advice, ok := missingKey[platform]; ok \x26\x26 false {")' $worker -run '^TestTheMissingKeySentenceNamesThePlatform$'
mutate "a restore starts where it cannot put master.key back" cmd/kenwerk/restore.go \
  's.replace("if !masterKeyInDataFolder(s.cfg) {", "if false {")' ./cmd/kenwerk/ -run '^TestTheCheckRefusesARestoreThatCouldNotPutTheKeyBack$'
mutate "restored files go to the user of the image" cmd/kenwerk/restore.go \
  's.replace("return fmt.Sprintf(\"%d:%d\", st.Uid, st.Gid), nil", "_ = st\n\t\treturn appUID, nil")' ./cmd/kenwerk/ -run '^TestRestoredFilesGoToTheServersUser$'
mutate "the first backup does not wait for the server's master.key" cmd/kenwerk/worker_run.go \
  's.replace("\t\treturn false, nil\n\t}\n\treturn false, fmt.Errorf(\"the server\x27s master.key", "\t\treturn true, nil\n\t}\n\treturn false, fmt.Errorf(\"the server\x27s master.key")' ./cmd/kenwerk/ -run '^TestTheFirstBackupWaitsForTheServersMasterKey$'
mutate "the restore commands ignore the worker's folders" cmd/kenwerk/restore.go \
  's.replace("workerSetting(lookup, settingBackupDir, defaultBackupDir)", "defaultBackupDir")' ./cmd/kenwerk/ -run '^TestTheRestoreCommandsTakeTheWorkersFolders$'
mutate "the LXC owner cannot end the server's sessions" deploy/install-lxc.sh \
  's.replace("GRANT pg_signal_backend TO kenwerk_owner;\n", "")' $app -run '^TestTheLXCOwnerMayEndTheServersSessions$'
mutate "a failed step names gpg's broken pipe beside psql" cmd/kenwerk/restore.go \
  's.replace("\tif len(lines) == 0 {\n\t\tlines = pipes\n\t}\n", "\tlines = append(lines, pipes...)\n")' ./cmd/kenwerk/ -run '^TestAFailedStepNamesWhatTheRestoreToolSaid$'
mutate "a failed step keeps the address without its password" cmd/kenwerk/restore.go \
  's.replace("s.ownerURL, \"<database>\"), address, \"<database>\")", "s.ownerURL, \"<database>\"), address+\"\\x00\", \"<database>\")")' ./cmd/kenwerk/ -run '^TestAFailedStepNamesWhatTheRestoreToolSaid$'
mutate "what a tool said has no bound" cmd/kenwerk/restore.go \
  's.replace("if len(msg) > maxToolSaid {", "if false {")' ./cmd/kenwerk/ -run '^TestWhatAToolSaidIsBounded$'
mutate "gpg stops before its integrity check when the reader is done" cmd/kenwerk/restore.go \
  's.replace("\" || exit; cat >/dev/null; }\"", "\" || exit; }\"")' ./cmd/kenwerk/ -run '^TestAToolThatStopsReadingEarlyLetsGpgFinish$'

# Spec 121, wave AU8: page steps, dangerous steps and the dry run.
mutate "an action type nobody judged is safe" internal/automation/dangerous.go \
  's.replace("\tcase safeStep:\n\t\treturn false", "\tcase safeStep, 0:\n\t\treturn false")' ./internal/automation/ -run '^TestATypeNobodyJudgedIsDangerous$'
mutate "a copy into another space is safe" internal/automation/dangerous.go \
  's.replace("return ruleSpace == nil || *a.SpaceID != *ruleSpace", "return false")' ./internal/automation/ -run '^TestACopyIsDangerousOnlyIntoAnotherSpace$'
mutate "a dry run of other steps counts" internal/automation/guard.go \
  's.replace("if r.dryRunAt == nil || r.dryRunHash != hash || r.dryRunBy != r.OwnerID {", "if r.dryRunAt == nil || r.dryRunBy != r.OwnerID {")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "a dry run older than a day counts" internal/automation/guard.go \
  's.replace("return age >= 0 \x26\x26 age < dryRunLifetime", "return age >= 0")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "a dry run from the future counts" internal/automation/guard.go \
  's.replace("return age >= 0 \x26\x26 age < dryRunLifetime", "return age < dryRunLifetime")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "the hash of a confirmation ignores the account" internal/automation/dangerous.go \
  's.replace("}{d, d.Format(), owner, account})", "}{d, d.Format(), owner, uuid.Nil})")' ./internal/automation/ -run '^TestAConfirmationNamesTheStepsAndWhoHoldsTheRule$'
mutate "the hash of a confirmation ignores the holder" internal/automation/dangerous.go \
  's.replace("}{d, d.Format(), owner, account})", "}{d, d.Format(), uuid.Nil, account})")' ./internal/automation/ -run '^TestAConfirmationNamesTheStepsAndWhoHoldsTheRule$'
mutate "a dangerous rule goes on without a dry run" internal/automation/guard.go \
  's.replace("if len(so.steps) > 0 \x26\x26 !e.rule.hasFreshDryRun(so.hash, s.now()) {", "if false {")' $app -run '^TestADangerousRuleNeedsADryRunBeforeItIsSwitchedOn$'
mutate "a dangerous rule goes on without a confirmation" internal/automation/guard.go \
  's.replace("if e.confirm != so.hash {", "if false {")' $app -run '^TestADryRunAloneIsNotAConfirmation$'
mutate "a dangerous rule that is on is not asked again when its steps change" internal/automation/guard.go \
  's.replace("return before == hash, nil", "return before != \"\", nil")' $app -run '^TestChangingTheStepsOfADangerousRuleThatIsOnAsksAgain$'
mutate "a dangerous rule that is on is asked again for a rename" internal/automation/guard.go \
  's.replace("return before == hash, nil", "return before == \"\", nil")' $app -run '^TestARuleThatWasOnBeforeTheGuardKeepsRunningAndIsNotAskedToStay$'
mutate "a test by someone who does not hold the rule counts" internal/automation/run.go \
  's.replace("if held {\n\t\t// Only a person holding", "if true {\n\t\t// Only a person holding")' $app -run '^TestADryRunByAnotherDoesNotCount$'
mutate "a take-over keeps the dry run of the previous holder" internal/automation/service.go \
  's.replace(", dry_run_at = NULL, dry_run_hash = NULL", "")' $app -run '^TestATakeOverEndsTheDryRunOfThePreviousHolder$'
mutate "a script token waits for approval to switch on a rule" internal/httpapi/handlers_rule_approval.go \
  's.replace("if p == nil || !p.ViaToken || !p.Assistant {", "if p == nil || !p.ViaToken {")' $app -run '^TestAScriptTokenIsHeldToTheGuardButNeedsNoApproval$'
mutate "an assistant switches on a dangerous rule without approval" internal/httpapi/handlers_rule_approval.go \
  's.replace("\tif !waits {\n", "\tif !waits || true {\n")' $app -run '^TestAnAssistantsSwitchOnOfATestedRuleWaitsForTheHolderAndIsAudited$'
mutate "an assistant is asked to approve a switch-on the guard refused" internal/automation/guard.go \
  's.replace("return so.asks(), err", "return so.asks(), nil")' $app -run '^TestAnAssistantIsRefusedAsAnyoneUntilTheDangerousRuleWasTried$'
mutate "a rule renames a page to its own text" internal/automation/actions_page.go \
  's.replace("s.Pages.Rename(ctx, c, page, expand(a.Title, values))", "s.Pages.Rename(ctx, c, page, a.Title)")' $app -run '^TestARuleRenamesAPageAndTheTitleMayHoldValues$'
mutate "a review date counts from the day after" internal/automation/actions_page.go \
  's.replace("AddDate(0, 0, a.Days)", "AddDate(0, 0, a.Days+1)")' $app -run '^TestARuleSetsTheReviewDateDaysAheadAndClearsIt$'
mutate "a step that clears the review sets one" internal/automation/actions_page.go \
  's.replace("if a.Mode != ModeSet {", "if a.Mode == \"\" {")' $app -run '^TestARuleSetsTheReviewDateDaysAheadAndClearsIt$'
mutate "a step that opens the comments closes them" internal/automation/actions_page.go \
  's.replace("a.Mode == ModeClose)", "a.Mode != ModeClose)")' $app -run '^TestARuleClosesAndOpensTheCommentsOfAPage$'
mutate "a page under an archived page is brought back" internal/automation/actions_page.go \
  's.replace("\"not_archived\", \"parent_archived\")", "\"not_archived\")")' $app -run '^TestARuleLeavesAPageInTheArchiveWhileThePageAboveItIsThere$'
mutate "a space without approvers fails the step to ask" internal/automation/actions_page.go \
  's.replace("\"controlled\", \"no_approvers\", \"nothing_to_approve\")", "\"controlled\", \"nothing_to_approve\")")' $app -run '^TestARuleThatAsksForApprovalInASpaceWithoutApproversSkipsTheStep$'
mutate "a rule asks the approvers about a draft" internal/pages/approvals.go \
  's.replace("RoundInput{UserIDs: people, Message: message, Published: true}", "RoundInput{UserIDs: people, Message: message}")' $app -run '^TestARuleAsksTheFixedApproversOfTheSpaceAboutThePublishedTextNotADraft$'
mutate "a review further than ten years ahead is accepted" internal/automation/definition.go \
  's.replace("maxReviewDays = 3650", "maxReviewDays = 36500")' $app -run '^TestTheCheckSaysWhatEachNewStepStillNeeds$'
mutate "a review in no days is accepted" internal/automation/definition.go \
  's.replace("case a.Days < 1 || a.Days > maxReviewDays:", "case a.Days < 0 || a.Days > maxReviewDays:")' $app -run '^TestTheCheckSaysWhatEachNewStepStillNeeds$'
mutate "a step to rename may have no title" internal/automation/definition.go \
  's.replace("return fault{code: \"give_new_title\", message: \"Give the new title.\"}", "return fault{}")' $app -run '^TestTheCheckSaysWhatEachNewStepStillNeeds$'
mutate "a step of an unknown type is an action" internal/automation/definition.go \
  's.replace("\t}\n\treturn fault{code: \"not_an_action\", message: \"Choose what this step does.\"}\n}", "\t}\n\treturn fault{}\n}")' $app -run '^TestTheCheckSaysWhatEachNewStepStillNeeds$'
mutate "the check names no dangerous step" internal/automation/dangerous.go \
  's.replace("if at.action.dangerous(ruleSpace) || d.inSweep(at) {", "if false \x26\x26 (at.action.dangerous(ruleSpace) || d.inSweep(at)) {")' $app -run '^TestTheCheckNamesTheDangerousStepsByPlace$'
mutate "the check counts the steps from one" internal/automation/dangerous.go \
  's.replace("DangerousStep{Step: at.index, Where: at.where, Type: at.action.Type}", "DangerousStep{Step: at.index + 1, Where: at.where, Type: at.action.Type}")' $app -run '^TestTheCheckNamesTheDangerousStepsByPlace$'
mutate_web "a dangerous card is not marked" src/views/rule-chain/chain-model.ts \
  's.replace("DANGEROUS_ACTIONS.includes(", "[].includes(")' src/views/rule-chain/chain-model.test.ts
mutate "an assistant's switch-on with take_over skips the approval" internal/automation/guard.go \
  's.replace("if err != nil || !held || !in.Enabled {", "if err != nil || !held || in.TakeOver || !in.Enabled {")' $app -run '^TestAnAssistantThatHoldsTheRuleCannotSkipApprovalWithTakeOver$'
mutate "a request the save would refuse for its name waits for approval" internal/automation/guard.go \
  's.replace("name, err := cleanName(in.Name)\n\tif err != nil {\n\t\treturn false, err\n\t}\n\tif err := s.checkSpaces", "name, err := in.Name, error(nil)\n\tif err != nil {\n\t\treturn false, err\n\t}\n\tif err := s.checkSpaces")' $app -run '^TestARequestTheSaveWouldRefuseIsNeverKeptForApproval$'
mutate "a request the save would refuse for its trigger waits for approval" internal/automation/guard.go \
  's.replace("if err := requireTrigger(in.Definition); err != nil {\n\t\treturn false, err", "if err := requireTrigger(in.Definition); err != nil \x26\x26 false {\n\t\treturn false, err")' $app -run '^TestARequestTheSaveWouldRefuseIsNeverKeptForApproval$'
mutate "an assistant's try counts" internal/automation/guard.go \
  's.replace("|| !triedByAPerson(c.Meta.Via) {", "{")' $app -run '^TestAnAssistantsTryDoesNotCountAndStoresNothing$'
mutate "a service account's try counts" internal/automation/guard.go \
  's.replace("if service, err := s.isServiceAccount(ctx, c.UserID); err != nil || service {", "if service, err := s.isServiceAccount(ctx, c.UserID); err != nil \x26\x26 service {")' $app -run '^TestAServiceAccountsTryDoesNotCount$'
mutate "the try of an assistant token is taken for a person's" internal/automation/guard.go \
  's.replace("return !via.Assistant \x26\x26 via.Kind", "return via.Kind")' ./internal/automation/ -run '^TestOnlyAPersonsOwnTryCounts$'
mutate "the try of an app connected through a grant counts" internal/automation/guard.go \
  's.replace("via.Kind != audit.ViaGrant \x26\x26 ", "")' ./internal/automation/ -run '^TestOnlyAPersonsOwnTryCounts$'
mutate "the try of a replayed request counts" internal/automation/guard.go \
  's.replace("via.PendingActionID == \"\" \x26\x26 ", "")' ./internal/automation/ -run '^TestOnlyAPersonsOwnTryCounts$'
mutate "the try of a request a person approved counts" internal/automation/guard.go \
  's.replace(" \x26\x26 via.ApprovedBy == \"\"", "")' ./internal/automation/ -run '^TestOnlyAPersonsOwnTryCounts$'
mutate "a try made by someone else than the holder counts" internal/automation/guard.go \
  's.replace(" || r.dryRunBy != r.OwnerID {", " {")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "a try of a rule that changed holder under it is kept" internal/automation/guard.go \
  's.replace("WHERE id = $1 AND owner_id = $4 AND account_id = $5", "WHERE id = $1 AND $4::uuid IS NOT NULL AND account_id = $5")' $app -run '^TestATryThatLostTheRuleToATakeOverWhileItRanDoesNotCount$'
mutate "a try of a rule that changed account under it is kept" internal/automation/guard.go \
  's.replace("WHERE id = $1 AND owner_id = $4 AND account_id = $5", "WHERE id = $1 AND owner_id = $4 AND $5::uuid IS NOT NULL")' $app -run '^TestATryThatLostTheRuleToATakeOverWhileItRanDoesNotCount$'
mutate "a try made this very moment does not count" internal/automation/guard.go \
  's.replace("return age >= 0 \x26\x26 age < dryRunLifetime", "return age > 0 \x26\x26 age < dryRunLifetime")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "a try exactly a day old counts" internal/automation/guard.go \
  's.replace("return age >= 0 \x26\x26 age < dryRunLifetime", "return age >= 0 \x26\x26 age <= dryRunLifetime")' ./internal/automation/ -run '^TestOnlyADryRunOfTheSameStepsWithinADayCounts$'
mutate "ending the pause of a dangerous rule asks nothing" internal/automation/guard.go \
  's.replace("if e.was == nil || !e.was.Enabled || e.was.PausedAt != nil {", "if e.was == nil || !e.was.Enabled {")' $app -run '^TestAPausedDangerousRuleNeedsATryAndApprovalToStartAgain$'
mutate "a body that is too large is answered as a bad one" internal/httpapi/handlers_rule_approval.go \
  's.replace("if errors.As(err, \x26tooLarge) {", "if errors.As(err, \x26tooLarge) \x26\x26 err == nil {")' $app -run '^TestABodyThatIsBrokenOrTooLargeIsAnsweredAndNeverPassedOn$'
# Spec 121, wave AU8 after the rebase: the guard covers the arm of a For each step, the conditions and the format.
mutate "a dangerous step inside a For each is not listed" internal/automation/dangerous.go \
  's.replace("if at.action.dangerous(ruleSpace) || d.inSweep(at) {", "if !at.inArm \x26\x26 (at.action.dangerous(ruleSpace) || d.inSweep(at)) {")' ./internal/automation/ -run '^TestADangerousStepInsideAForEachIsListedAtItsPlace$'
mutate "a step of an arm is counted at the For each step" internal/automation/guard.go \
  's.replace("return whereInArm(i, \"step/\"+strconv.Itoa(j))", "return whereInArm(i, \"step/\"+strconv.Itoa(j+1))")' ./internal/automation/ -run '^TestADryRunCountsTheStepsInsideAForEachAtTheirPlace$'
mutate "the hash leaves out the conditions" internal/automation/dangerous.go \
  's.replace("}{d, d.Format(), owner, account})", "}{Definition{Trigger: d.Trigger, Actions: d.Actions}, d.Format(), owner, account})")' ./internal/automation/ -run '^TestTheGuardHashCoversTheConditionsAndTheArm$'
mutate "a rule does not say what its trigger gives" internal/automation/guard.go \
  's.replace("r.Gives = r.Definition.Trigger.gives()", "r.Gives = \"\"")' $app -run '^TestADangerousRuleCannotBeMadeSwitchedOn$'
mutate "a dangerous step inside a For each needs no try" internal/automation/dangerous.go \
  's.replace("if at.action.dangerous(ruleSpace) || d.inSweep(at) {", "if !at.inArm \x26\x26 (at.action.dangerous(ruleSpace) || d.inSweep(at)) {")' $app -run '^TestADangerousStepInsideAForEachAsksLikeOneAtTheTop$'
mutate "the page steps of AU8 are of format 1" internal/automation/format.go \
  's.replace("ActRename: 2, ActUnarchive: 2, ActSetReview: 2, ActAskApproval: 2,", "ActRename: 1, ActUnarchive: 1, ActSetReview: 1, ActAskApproval: 1,")' ./internal/automation/ -run '^TestEveryNewKindHasAFormatAboveOne$'
# The Automation screen (spec 121, wave AU3): whose runs and rules the lists show, and what of a
# rule or a page a person who may not manage it or see it is told.
mutate "the run log of a space reads the runs of every space" internal/automation/runlog.go \
  's.replace("`WHERE r.space_id = $1`", "`WHERE r.space_id = $1 OR true`")' $app -run '^TestARunOfARuleTheViewerMayNotManageStaysOut$'
mutate "the run log of the administration reads every rule" internal/automation/runlog.go \
  's.replace("WHERE (r.space_id IN (SELECT ps.space_id FROM perm_spaces($1::uuid,", "WHERE (true OR r.space_id IN (SELECT ps.space_id FROM perm_spaces($1::uuid,")' $app -run '^TestTheRunLogOfTheAdministrationHoldsInstanceRulesAndRulesOfSpacesItManages$'
mutate "the run log names a page the reader may not see" internal/automation/runlog.go \
  's.replace("if found, ok := titles[**id]; ok {", "if found, ok := titles[**id]; ok || true {")' $app -run '^TestAPageTheViewerMayNotSeeIsNotNamedInTheRunLog$'
mutate "a page the log did not ask the title of keeps its id" internal/automation/runlog.go \
  's.replace("*hidden, *id = true, nil", "*hidden = true")' $app -run '^TestNoIdOfAPageSurvivesInTheRunLogPastTheOnesItAsksTheTitlesOf$'
mutate "the run log turns the page one run too far" internal/automation/runlog.go \
  's.replace("(x.created_at, x.id) < ($%[1]d", "(x.created_at, x.id) <= ($%[1]d")' $app -run '^TestTheRunLogGivesFiftyRowsAPageAndSaysHowManyThereAre$'
mutate "runs that share a moment are not told apart" internal/automation/runlog.go \
  's.replace("ORDER BY x.created_at DESC, x.id DESC LIMIT", "ORDER BY x.created_at DESC LIMIT")' $app -run '^TestRunsThatShareAMomentAreTurnedThroughOnceEach$'
mutate "a credential limited to spaces reads the runs of every space" internal/automation/runlog.go \
  's.replace("args: []any{c.UserID, permissions.CredentialSpaces(ctx)}", "args: []any{c.UserID, nil}")' $app -run '^TestACredentialLimitedToSpacesReadsNoRunOfAnotherSpace$'
mutate "a page outside the limit of a credential is named in the log" internal/automation/runlog.go \
  's.replace("c.UserID, ids, permissions.CredentialSpaces(ctx))", "c.UserID, ids, nil)")' $app -run '^TestALimitedCredentialIsToldNoPageOutsideItsSpacesAndNoLogOfAnotherSpace$'
mutate "a limited credential reads the runs of an instance rule on pages of other spaces" internal/automation/runlog.go \
  's.replace("AND ($2::uuid[] IS NULL", "AND (true")' $app -run '^TestACredentialLimitedToSpacesReadsNoRunOfAnotherSpace$'
mutate "a pause leaves no run in the log" internal/automation/match.go \
  's.replace("ids.New(), r.ID, at.event, at.context, reportPaused); err != nil {", "ids.New(), r.ID, at.event, at.context, \"\"); err != nil {")' $app -run '^TestARulePausedAtItsLimitLeavesARunThatSaysSo$'
mutate "a space's list shows an instance rule in full" internal/automation/rulelist.go \
  's.replace("actions = append(actions, Action{Type: a.Type})", "actions = append(actions, a)")' $app -run '^TestTheListOfASpaceShowsTheRulesOfTheInstanceThatActThereAndOnlyReadsThem$'
mutate "a space's list shows an instance rule that acts elsewhere" internal/automation/rulelist.go \
  's.replace("= 0 OR r.definition->\x27spaces\x27 ? {1}::text)", "= 0 OR true)")' $app -run '^(TestTheListOfASpaceShowsTheRulesOfTheInstanceThatActThereAndOnlyReadsThem|TestAnInstanceRuleThatNamesTheSpaceActsThereAndOneThatNamesOthersDoesNot)$'
mutate "a space's list names the owner of an instance rule to anyone" internal/automation/rulelist.go \
  's.replace("r.readOnly(slices.Contains(visible, r.OwnerID))", "r.readOnly(slices.Contains(visible, r.OwnerID) || true)")' $app -run '^TestTheListOfASpaceNamesTheOwnerOfAnInstanceRuleOnlyToWhoMaySeeThem$'
mutate "the list of the administration shows the rules of every space" internal/automation/rulelist.go \
  's.replace("OR r.space_id IN (SELECT ps.space_id FROM perm_spaces({1}, {2}, {3}) ps)", "OR true")' $app -run '^TestTheAdministrationListNamesWhereEachRuleActs$'
mutate "the list ignores where a rule acts" internal/automation/rulelist.go \
  's.replace("q.add(`r.space_id IS NOT NULL`)", "q.add(`true`)")' $app -run '^TestTheListFiltersByNameOwnerActionTriggerAndPlace$'
mutate "the list cannot tell that it was cut" internal/automation/rulelist.go \
  's.replace("\" ORDER BY r.name LIMIT \"+strconv.Itoa(maxRulesListed+1)", "\" ORDER BY r.name LIMIT \"+strconv.Itoa(maxRulesListed)")' $app -run '^TestTheListCapsWhatMatchesAndSaysSoWithoutHidingARuleThatWasAskedFor$'
mutate "the list holds more rules than its cap" internal/automation/rulelist.go \
  's.replace("found = found[:min(len(found), maxRulesListed)]", "found = found[:len(found)]")' $app -run '^TestTheListCapsWhatMatchesAndSaysSoWithoutHidingARuleThatWasAskedFor$'
mutate "the list does not turn round" internal/automation/rulelist.go \
  's.replace("\t\tif reverse {\n\t\t\tc = -c\n\t\t}\n", "")' $app -run '^TestTheListSortsByEveryColumnAndTheColumnsGiveDifferentOrders$'
mutate "the list orders by the owner as it does by the trigger" internal/automation/rulelist.go \
  's.replace("return compareText(a.OwnerName, b.OwnerName)", "return strings.Compare(a.Definition.Trigger.Kind, b.Definition.Trigger.Kind)")' $app -run '^TestTheListSortsByEveryColumnAndTheColumnsGiveDifferentOrders$'
mutate "a group that exists is said to be gone" internal/automation/service.go \
  's.replace("SELECT id FROM groups WHERE id = ANY ($1)", "SELECT id FROM groups WHERE id = ANY ($1) AND false")' $app -run '^TestTheListOfRulesCostsTheSameQueriesWhateverTheRules$'
mutate "a rule is held by whoever lent no account" internal/automation/service.go \
  's.replace("held[i] = slices.Contains(service, rules[i].AccountID)", "held[i] = !slices.Contains(service, rules[i].AccountID)")' $app -run '^TestTheListOfRulesCostsTheSameQueriesWhateverTheRules$'
mutate "a host nobody allowed is let through" internal/outward/outward.go \
  's.replace("if !slices.Contains(known, host) {", "if !slices.Contains(known, host) \x26\x26 false {")' $app -run '^TestTheListOfRulesCostsTheSameQueriesWhateverTheRules$'
mutate "an import takes the rules that pass and leaves out the rest" internal/automation/service.go \
  's.replace("return nil, inRule(i, in.Name, err)", "_ = inRule(i, in.Name, err)\n\t\t\tcontinue")' $app -run '^TestAnImportAddsEveryRuleOrNone$'
mutate "an import switches rules on" internal/automation/service.go \
  's.replace("in.Enabled, in.AccountID, in.TakeOver = false, nil, false", "in.AccountID, in.TakeOver = nil, false")' $app -run '^TestAnImportMakesRulesThatAreOffAndActAsWhoImportedThem$'
mutate "an import takes a list of any length" internal/automation/service.go \
  's.replace("len(list) > maxImportedRules", "len(list) > 1000")' $app -run '^TestOnlyWhoManageRulesImportThemAndASizeIsEnforced$'
mutate_web "a rule only read in a list can be switched" src/views/automation/automation-model.ts \
  's.replace("if (rule.read_only) return { on, enabled: false, reason: \x27read_only\x27 };", "")' src/views/automation/automation-model.test.ts
mutate_web "a rule held by someone else can be turned on" src/views/automation/automation-model.ts \
  's.replace("if (!rule.you_hold) return", "if (false) return")' src/views/automation/automation-model.test.ts
mutate_web "a rule that needs fixing can be turned on" src/views/automation/automation-model.ts \
  's.replace("if (rule.problems.length > 0)", "if (rule.problems.length > 99)")' src/views/automation/automation-model.test.ts
mutate_web "a rule is not marked near its limit until it is over four fifths" src/views/automation/usage-model.ts \
  's.replace("peak >= limit * NEAR_LIMIT_SHARE", "peak > limit * NEAR_LIMIT_SHARE")' src/views/automation/usage-model.test.ts
mutate_web "a rule at its limit is not marked as reached" src/views/automation/usage-model.ts \
  's.replace("if (peak >= limit) return \x27reached\x27;", "if (peak > limit) return \x27reached\x27;")' src/views/automation/usage-model.test.ts
mutate_web "a code of a step that has no words is shown" src/views/automation/run-types.ts \
  's.replace("return known ? { key: known } : null;", "return known ? { key: known } : { key: \x27gone\x27 };")' src/views/automation/run-types.test.ts
# The guard for dangerous steps on the rows and the imports of the Automation screen (wave AU3 on AU8).
mutate "a row of the list does not say which steps need a try" internal/automation/service.go \
  's.replace("if rules[i], err = s.withGuard(rules[i]); err != nil {", "if _, err = s.withGuard(rules[i]); err != nil {")' $app -run '^TestSwitchingOnADangerousRuleFromTheListNeedsATryAndAConfirmation$'
mutate "the answer of an import leaves out the steps that need a try" internal/automation/service.go \
  's.replace("if guarded, err := s.withGuard(r); err == nil {", "if guarded, err := s.withGuard(r); err == nil \x26\x26 false {")' ./internal/automation/ -run '^TestAnImportThatCannotBeReadBackStillAnswersWithTheRulesItMade$'
mutate "the owner filter of a space finds rules whose owner the reader may not see" internal/automation/rulelist.go \
  's.replace("AND (r.space_id IS NOT NULL OR EXISTS", "AND (true OR EXISTS")' $app -run '^TestTheOwnerFilterOfASpaceNeverShowsWhoOwnsAnInstanceRuleToWhoMayNotSeeThem$'
mutate "the filter takes a name of any length" internal/httpapi/handlers_automation_screen.go \
  's.replace("utf8.RuneCountInString(out.Name) > maxFilterNameRunes", "utf8.RuneCountInString(out.Name) > 100000")' $httpapi -run '^TestTheRuleFilterRefusesWhatItDoesNotKnow$'
mutate "the filter takes a step that does not exist" internal/automation/rulelist.go \
  's.replace("return judged || kind == ActForEach", "return judged || true")' $httpapi -run '^TestTheRuleFilterRefusesWhatItDoesNotKnow$'
mutate "the filter takes a trigger that does not exist" internal/automation/rulelist.go \
  's.replace("|| slices.Contains(eventTriggers, kind)", "|| true")' $httpapi -run '^TestTheRuleFilterRefusesWhatItDoesNotKnow$'
mutate_web "the switch of the list never asks for a try first" src/views/automation/automation-model.ts \
  's.replace("return !switchState(rule).on \x26\x26 asks;", "return false;")' src/views/automation/automation-model.test.ts
mutate_web "the switch of the list asks for a try of a rule that is on" src/views/automation/automation-model.ts \
  's.replace("return !switchState(rule).on \x26\x26 asks;", "return true \x26\x26 asks;")' src/views/automation/automation-model.test.ts
# The small fix wave (FX17): the migration race, the trusted proxies, the stop of the backup service,
# the scanner services, the filters of the run log, the log of an import and the upload refused for size.
mutate "a migration run takes no check under its lock" internal/db/migrate.go \
  's.replace("\tif opts.Check != nil {\n", "\tif opts.Check != nil \x26\x26 false {\n")' ./internal/db/ -run '^TestAMigrationRunStopsWhereItsCheckRefuses$'
mutate "the check before an upgrade runs outside the migration lock" internal/app/upgrade.go \
  's.replace("\t\topts := db.Options{Log: a.log, Check: a.checkBeforeUpgrade}\n", "\t\tif err := a.checkBeforeUpgrade(ctx, owner); err != nil {\n\t\t\treturn err\n\t\t}\n\t\topts := db.Options{Log: a.log}\n")' $app -run '^TestANodeStartingWhileAnotherUpgradesLeavesOneMarkerOfTheUpgrade$'
mutate "the session settings are written outside the migration lock" internal/db/session_settings.go \
  's.replace("if err := pollLock(ctx, tx, \"SELECT pg_try_advisory_xact_lock($1)\"); err != nil {", "if err := error(nil); err != nil {")' ./internal/db/ -run '^TestNodesApplyingTheSessionSettingsTogetherAllSucceed$'
mutate "the run log takes a trigger that does not exist" internal/automation/runlog.go \
  's.replace("if q.Trigger != \"\" \x26\x26 !KnownTrigger(q.Trigger) {", "if q.Trigger != \"\" \x26\x26 !KnownTrigger(q.Trigger) \x26\x26 false {")' ./internal/automation/ -run '^TestARunQueryRefusesATriggerOrStepThatDoesNotExist$'
mutate "the run log takes a step that does not exist" internal/automation/runlog.go \
  's.replace("if q.Action != \"\" \x26\x26 !KnownAction(q.Action) {", "if q.Action != \"\" \x26\x26 !KnownAction(q.Action) \x26\x26 false {")' ./internal/automation/ -run '^TestARunQueryRefusesATriggerOrStepThatDoesNotExist$'
mutate "an import that cannot be read back is not recorded" internal/automation/service.go \
  's.replace("func (s *Service) logger() *slog.Logger {\n\tif s.Log == nil {", "func (s *Service) logger() *slog.Logger {\n\tif true {")' ./internal/automation/ -run '^TestAnImportThatCannotBeReadBackIsRecordedOnceWithTheIdsOfItsRules$'
mutate "the record of an import names no rule" internal/automation/service.go \
  's.replace("\t\t\"rules\", ruleIDs, \"error\", err)", "\t\t\"error\", err)")' ./internal/automation/ -run '^TestAnImportThatCannotBeReadBackIsRecordedOnceWithTheIdsOfItsRules$'
mutate "a default trust takes in every network of Docker" compose.yaml \
  's.replace("::1/128,${KENWERK_NETWORK_SUBNET:-172.16.239.0/24}}", "::1/128,172.16.0.0/12}")' $app -run '^TestTheDefaultTrustedProxiesAreTheLoopbackAndTheAppsOwnNetworkOnly$'
mutate "the network of the app is left to Docker" compose.yaml \
  's.replace("        - subnet: ${KENWERK_NETWORK_SUBNET:-172.16.239.0/24}\n", "        - subnet: ${KENWERK_NETWORK_SUBNET:-172.20.0.0/24}\n")' $app -run '^(TestTheAppsNetworkIsPinnedOutsideWhatDockerGivesTheHelpers|TestTheDefaultTrustedProxiesAreTheLoopbackAndTheAppsOwnNetworkOnly)$'
mutate "the backup service is cut at ten seconds" compose.yaml \
  's.replace("    stop_grace_period: 30m\n", "")' $app -run '^TestComposeLetsTheBackupServiceFinishARunningBackup$'
mutate "a worker pod is cut at thirty seconds" deploy/helm/kenwerk/templates/_helpers.tpl \
  's.replace("terminationGracePeriodSeconds: 1800", "terminationGracePeriodSeconds: 30")' $app -run '^TestTheChartLetsAWorkerPodFinishARunningBackup$'
mutate "the scanner writes the signatures" compose.yaml \
  's.replace("      - clamav:/var/lib/clamav:ro\n", "      - clamav:/var/lib/clamav\n")' $app -run '^TestOnlyTheUpdaterWritesTheSignatures$'
mutate "the scanner runs as root" compose.yaml \
  's.replace("    user: \"100:101\"\n    entrypoint:\n      - sh\n", "    entrypoint:\n      - sh\n")' $app -run '^TestTheScannerServicesRunAsTheClamavUser$'
mutate "the scanner writes to its root" compose.yaml \
  's.replace("    read_only: true\n    # clamd writes a stream", "    # clamd writes a stream")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "the updater keeps its capabilities" compose.yaml \
  's.replace("    cap_drop: [ALL]\n    mem_limit: 2g\n    pids_limit: 64\n", "    mem_limit: 2g\n    pids_limit: 64\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "the updater takes all the memory" compose.yaml \
  's.replace("    mem_limit: 2g\n    pids_limit: 64\n", "    pids_limit: 64\n")' $app -run '^TestEveryOptionalServiceIsKeptApart$'
mutate "the backup service migrates without asking for a backup" internal/app/tend.go \
  's.replace("Check: check, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}", "Check: func(context.Context, db.Conn) error { _ = check; return nil }, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}")' $app -run '^TestTheBackupServiceWaitsForABackupBeforeAnUpgrade$'
mutate "the backup service asks for a backup before it holds the migration lock" internal/app/tend.go \
  's.replace("\t\tcheck := func(ctx context.Context, conn db.Conn) error {\n\t\t\treturn CheckBackupBeforeMigrating(ctx, conn, migs, o.BackupMaxAge, BackupRequired, o.Log)\n\t\t}\n\t\tif rep.Expand, err = migrateAsOwner(ctx, owner, migs, o.expandOptions(check), o.AppRole); err != nil {", "\t\tif err = CheckBackupBeforeMigrating(ctx, owner, migs, o.BackupMaxAge, BackupRequired, o.Log); err != nil {\n\t\t\treturn rep, err\n\t\t}\n\t\tif rep.Expand, err = migrateAsOwner(ctx, owner, migs, o.expandOptions(nil), o.AppRole); err != nil {")' $app -run '^TestTheBackupServiceWhileAnotherUpgradesLeavesOneMarkerOfTheUpgrade$'
mutate "kenwerk migrate upgrades without asking for a backup" cmd/kenwerk/main.go \
  's.replace("db.Options{IncludeContract: *contract, Log: log, Check: check}", "db.Options{IncludeContract: *contract, Log: log, Check: func(context.Context, db.Conn) error { _ = check; return nil }}")' ./cmd/kenwerk/ -run '^TestMigrateRefusesAnUpgradeWithoutABackupAndGoesOnWhenToldTo$'
mutate "only the first line of X-Forwarded-For is read" internal/httpapi/middleware.go \
  's.replace("strings.Split(strings.Join(r.Header.Values(\"X-Forwarded-For\"), \",\"), \",\")", "strings.Split(r.Header.Get(\"X-Forwarded-For\"), \",\")")' ./internal/httpapi/ -run '^TestClientIPReadsEveryLineOfXForwardedFor$'
mutate "the port of the app is published beyond the machine by default" compose.yaml \
  's.replace("ports: [\"${KENWERK_BIND:-127.0.0.1}:", "ports: [\"${KENWERK_BIND:-0.0.0.0}:")' $app -run '^TestThePortIsPublishedOnThisMachineOnlyWhileTheAppsNetworkIsTrusted$'
mutate "a migration check takes a second connection of the pool" internal/db/migrate.go \
  's.replace("opts.Check(ctx, conn)", "opts.Check(ctx, pool)")' $app -run '^TestTheCheckBeforeAnUpgradeNeedsNoSecondConnection$'
mutate "a first run that stops partway is not noted" internal/db/install_note.go \
  's.replace("\tif nothingApplied {\n", "\tif nothingApplied \x26\x26 false {\n")' ./internal/db/ -run '^TestAFirstRunThatFailsPartwayLeavesTheInstallUnfinishedUntilARunFinishes$'
mutate "a finished first run keeps its note" internal/db/migrate.go \
  's.replace("\tif installing {\n\t\treturn rep, noteInstallFinished(ctx, conn)\n\t}\n", "\tif installing {\n\t\treturn rep, nil\n\t}\n")' ./internal/db/ -run '^TestAFirstRunThatFailsPartwayLeavesTheInstallUnfinishedUntilARunFinishes$'
mutate "the status does not read the note of an unfinished install" internal/db/compat.go \
  's.replace("func (s SchemaStatus) FreshInstall() bool { return s.Newest == 0 || s.InstallUnfinished }", "func (s SchemaStatus) FreshInstall() bool { return s.Newest == 0 }")' $app -run '^TestTheNextStartAfterAFirstMigrationThatFailedPartwayIsNoUpgrade$'
mutate "the backup service takes an unfinished install for an upgrade" internal/app/upgrade.go \
  's.replace("if st.PendingExpand == 0 || st.FreshInstall() {", "if st.PendingExpand == 0 || st.Newest == 0 {")' $app -run '^TestTheNextStartAfterAFirstMigrationThatFailedPartwayIsNoUpgrade$'
mutate "a node takes an unfinished install for an upgrade" internal/app/upgrade.go \
  's.replace("isNewInstall := st.FreshInstall()", "isNewInstall := st.Newest == 0")' $app -run '^TestTheNextStartAfterAFirstMigrationThatFailedPartwayIsNoUpgrade$'
mutate_web "an upload refused by a proxy is shown as a lost connection" src/upload-failure.ts \
  's.replace("error.status === PAYLOAD_TOO_LARGE", "error.status === 0")' src/upload-failure.test.ts
mutate_web "a refusal that Kenwerk worded is taken for a proxy's" src/upload-failure.ts \
  's.replace("error.code === \x27error\x27", "error.code !== \x27\x27")' src/upload-failure.test.ts
# The Runs tab of a rule (spec 121, wave AU2): who reads the runs of one rule, that no run, cursor or
# place of another rule reaches them, and that no page id or title leaves to someone who may not see it.
mutate "the runs of a rule read the runs of every rule" internal/automation/ruleruns.go \
  's.replace("WHERE x.rule_id = $1", "WHERE (x.rule_id = $1 OR true)")' $app -run '^(TestTheCursorOfAnotherRulesLogOnlyTurnsThroughThisRulesRuns|TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime)$'
mutate "a run is found under the address of another rule" internal/automation/ruleruns.go \
  's.replace("WHERE x.rule_id = $1 AND x.id = $2", "WHERE (x.rule_id = $1 OR true) AND x.id = $2")' $app -run '^TestARunIsNotFoundUnderTheAddressOfAnotherRule$'
mutate "someone who does not manage a rule reads its runs" internal/automation/ruleruns.go \
  's.replace("return s.mayManage(ctx, c, spaceID)", "return nil")' $app -run '^TestOnlyWhoManageARuleReadItsRuns$'
mutate "a run of a rule keeps the id of a page its reader may not see" internal/automation/runlog.go \
  's.replace("*hidden, *id = true, nil", "*hidden = true")' $app -run '^(TestARunsPageIsNamedOnlyAsTheViewerMaySeeIt|TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone)$'
mutate "a credential limited to spaces manages a rule of the instance" internal/automation/service.go \
  's.replace("if spaceID == nil \x26\x26 permissions.CredentialSpaces(ctx) != nil {", "if false {")' $app -run '^TestACredentialLimitedToSpacesReadsAndChangesNoRuleOfTheInstance$'
mutate "the administration is shut to a credential limited to spaces" internal/automation/service.go \
  's.replace("if spaceID != nil {\n\t\treturn s.Perms.RequireSpace(ctx, s.Pool, c.UserID, *spaceID, permissions.SpaceAutomation)\n\t}\n\tallowed", "if spaceID != nil {\n\t\treturn s.Perms.RequireSpace(ctx, s.Pool, c.UserID, *spaceID, permissions.SpaceAutomation)\n\t}\n\tif permissions.CredentialSpaces(ctx) != nil {\n\t\treturn apperr.Forbidden()\n\t}\n\tallowed")' $app -run '^TestACredentialLimitedToSpacesReadsNoRunOfAnotherSpace$'
mutate "the administration lists the rules of the instance to a credential limited to spaces" internal/automation/rulelist.go \
  's.replace("(r.space_id IS NULL AND {3}::uuid[] IS NULL) OR r.space_id IN", "r.space_id IS NULL OR r.space_id IN")' $app -run '^TestTheAdministrationsListOfRulesHoldsNoRuleOfTheInstanceForACredentialLimitedToSpaces$'
mutate "a cursor past the end of the pages of a step is taken" internal/automation/ruleruns.go \
  's.replace("if offset > len(named) {", "if offset > len(named)+1<<40 {")' $app -run '^TestACursorPastTheEndOfTheStepsPagesIsRefusedAndNeverGivesANegativeNext$'
mutate "a cursor one past the end of the pages of a step is taken" internal/automation/ruleruns.go \
  's.replace("if offset > len(named) {", "if offset > len(named)+1 {")' $app -run '^TestACursorPastTheEndOfTheStepsPagesIsRefusedAndNeverGivesANegativeNext$'
mutate "the steps of an open run keep the ids of their pages" internal/automation/ruleruns.go \
  's.replace("out = append(out, LoggedStep{Index: st.Index, Place: st.Place,", "out = append(out, LoggedStep{PageID: st.PageID, Index: st.Index, Place: st.Place,")' $app -run '^TestAnOpenRunTellsEachStepWithCountsAndNoPage$'
mutate "the runs of a rule turn the page on a run it already gave" internal/automation/ruleruns.go \
  's.replace("last := out.Runs[runsPerPage-1]", "last := out.Runs[runsPerPage-2]")' $app -run '^(TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime|TestTheCursorOfAnotherRulesLogOnlyTurnsThroughThisRulesRuns)$'
mutate "the runs of a rule turn the page back onto the last run it gave" internal/automation/ruleruns.go \
  's.replace("(x.created_at, x.id) < ($5, $6::uuid)", "(x.created_at, x.id) <= ($5, $6::uuid)")' $app -run '^TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime$'
mutate "the runs of a rule do not count the first page" internal/automation/ruleruns.go \
  's.replace("if after == nil {", "if after != nil {")' $app -run '^TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime$'
mutate "the runs of a rule take a status that does not exist" internal/automation/ruleruns.go \
  's.replace("if q.Status != \"\" \x26\x26 !slices.Contains(RunStatuses, q.Status) {", "if false {")' $app -run '^TestARulesRunsAreFilteredByStatusAndPeriodAndTurnedFiftyAtATime$'
mutate "the pages of a step say there is another page when there is none" internal/automation/ruleruns.go \
  's.replace("if len(named)-offset > runsPerPage {", "if len(named)-offset >= runsPerPage {")' $app -run '^(TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone|TestAStepWithExactlyFiftyPagesHasNoNextAndOtherStepsAreToldApart)$'
mutate "the pages of a step begin at the start on every page" internal/automation/ruleruns.go \
  's.replace("out.Pages = named[offset:min(offset+runsPerPage, len(named))]", "out.Pages = named[:min(offset+runsPerPage, len(named))]")' $app -run '^TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone$'
mutate "a place the run never had gives an empty list instead of not found" internal/automation/ruleruns.go \
  's.replace("if !slices.ContainsFunc(run.Steps", "if false \x26\x26 !slices.ContainsFunc(run.Steps")' $app -run '^(TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone|TestAStepWithExactlyFiftyPagesHasNoNextAndOtherStepsAreToldApart)$'
mutate "the pages of a step hold the pages of the other steps" internal/automation/ruleruns.go \
  's.replace("st.Place != place || st.PageID == nil", "st.PageID == nil")' $app -run '^(TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone|TestAStepWithExactlyFiftyPagesHasNoNextAndOtherStepsAreToldApart|TestTheStepsOfAnArmAreToldByTheirPlaceInIt)$'
mutate "the pages of a step hold a line that acted on no page" internal/automation/ruleruns.go \
  's.replace("st.Place != place || st.PageID == nil", "st.Place != place")' $app -run '^(TestThePagesOfOneStepComeFiftyAtATimeInTheOrderTheyWereDone|TestAStepWithExactlyFiftyPagesHasNoNextAndOtherStepsAreToldApart|TestTheStepsOfAnArmAreToldByTheirPlaceInIt)$'
mutate "any text is the place of a step" internal/automation/ruleruns.go \
  's.replace("return placePattern.MatchString(place)", "return true")' ./internal/automation/ -run '^TestAPlaceIsValidOnlyAsOneOrTwoNumbers$'
mutate "a number of any length is part of a place" internal/automation/ruleruns.go \
  's.replace("len(text) > maxRunPlaceDigits", "len(text) > 99")' ./internal/automation/ -run '^TestPlaceOfKeyKeepsTheNumbersOfAStepAndNeverAPage$'
mutate "the notes of a step in an arm belong to the outer step only" internal/automation/ruleruns.go \
  's.replace("if len(parts) > 1 \x26\x26 isPlaceNumber(parts[1]) {", "if len(parts) > 1 {")' ./internal/automation/ -run '^TestPlaceOfKeyKeepsTheNumbersOfAStepAndNeverAPage$'
mutate "the steps of an arm are told before the step that holds them" internal/automation/ruleruns.go \
  's.replace("return cmp.Or(cmp.Compare(ao, bo), cmp.Compare(ai, bi))", "return cmp.Or(cmp.Compare(ao, bo), cmp.Compare(ai, ai)+cmp.Compare(bi, bi))")' ./internal/automation/ -run '^TestStepsAreTalliedByPlaceStateAndNoteInTheOrderOfTheirPlaces$'
mutate "the steps of a run that ended differently are told as one line" internal/automation/ruleruns.go \
  's.replace("key := group{st.Place, st.State, st.Note}", "key := group{st.Place, \"\", st.Note}")' ./internal/automation/ -run '^TestStepsAreTalliedByPlaceStateAndNoteInTheOrderOfTheirPlaces$'
mutate "the time of a tallied step is not the sum of its lines" internal/automation/ruleruns.go \
  's.replace("total += *line.TookMs", "total = *line.TookMs")' ./internal/automation/ -run '^TestTheTimeOfATalliedStepIsTheSumOfItsLines$'
mutate "a step in an arm has the index of no step" internal/automation/runlog.go \
  's.replace("number, _, _ := strings.Cut(placeOfKey(key), \".\")", "number := key")' ./internal/automation/ -run '^TestTheIndexOfAStepInAnArmIsThatOfItsOuterStep$'
mutate_web "a move to another tab of the rule asks to leave" src/views/rule-chain/rule-tabs.ts \
  's.replace("return RULE_TABS.some((tab) => path === ruleTabAddress(ruleId, tab));", "return false;")' src/views/rule-chain/rule-tabs.test.ts
mutate_web "a move to another rule stays on the screen" src/views/rule-chain/rule-tabs.ts \
  's.replace("return RULE_TABS.some((tab) => path === ruleTabAddress(ruleId, tab));", "return RULE_TABS.some((tab) => path.endsWith(ruleTabAddress(\x27\x27, tab)));")' src/views/rule-chain/rule-tabs.test.ts
mutate_web "a filter in the address of a tab asks to leave" src/views/rule-chain/rule-tabs.ts \
  's.replace("to.split(/[?#]/, 1)[0] ?? \x27\x27", "to")' src/views/rule-chain/rule-tabs.test.ts
mutate_web "the first tab of a rule has an address of its own" src/views/rule-chain/rule-tabs.ts \
  's.replace("return named \x26\x26 named !== \x27rule\x27 ? named : null;", "return named ?? null;")' src/views/rule-chain/rule-tabs.test.ts
mutate_web "a step is numbered from zero in a run" src/views/automation/run-types.ts \
  's.replace("String(Number(part) + 1)", "part")' src/views/automation/run-types.test.ts
mutate_web "the button to show each page repeats on every line of a step" src/views/automation/run-types.ts \
  's.replace("const first = step.place !== undefined \x26\x26 !shown.has(step.place);", "const first = step.place !== undefined;")' src/views/automation/run-types.test.ts
mutate_web "the button to show each page counts a line as a page" src/views/automation/run-types.ts \
  's.replace("(step.pages ?? 0)", "1")' src/views/automation/run-types.test.ts
mutate_web "the runs of a rule ask for the first page again" src/views/automation/automation-model.ts \
  's.replace("if (cursor) out.set(\x27cursor\x27, cursor);", "")' src/views/automation/automation-model.test.ts
mutate_web "the runs of a rule ignore the status in the address" src/views/automation/automation-model.ts \
  's.replace("new URLSearchParams(queryOf(params, [\x27status\x27]))", "new URLSearchParams()")' src/views/automation/automation-model.test.ts
# Spec 121, wave AU10: signed outgoing calls and the refusal of the installation's own origin.
mutate "a call to the installation itself is let through" internal/outward/outward.go \
  's.replace("if s.isOwnOrUnclear(u) {", "if false \x26\x26 s.isOwnOrUnclear(u) {")' ./internal/outward/ -run '^(TestACallToTheInstanceItselfIsRefused|TestTheCheckOfManyAddressesRefusesTheOwnAddressToo)$'
mutate "an installation that does not know its own host lets every address through" internal/outward/outward.go \
  's.replace("if err != nil || s.ownHost == \"\" {", "if err != nil {")' ./internal/outward/ -run '^TestAServiceWithoutAnOwnHostRefusesEveryAddress$'
mutate "a host that cannot be put in the one form is let through" internal/outward/outward.go \
  's.replace("if err != nil || s.ownHost == \"\" {", "_ = err\n\tif s.ownHost == \"\" {")' ./internal/outward/ -run '^TestAHostThatCannotBeReadIsRefusedLikeTheOwnOne$'
mutate "the own host with a dot at its end is another host" internal/outward/outward.go \
  's.replace("strings.TrimSuffix(strings.ToLower(host), \".\")", "strings.ToLower(host)")' ./internal/outward/ -run '^TestACallToTheInstanceItselfIsRefused$'
mutate "the own address in the mapped form is another address" internal/outward/outward.go \
  's.replace("return a.Unmap().String(), nil", "return a.String(), nil")' ./internal/outward/ -run '^TestTheOwnAddressIsKnownInItsMappedFormToo$'
mutate "the own name in other letters is another name" internal/outward/outward.go \
  's.replace("return idna.Lookup.ToASCII(host)", "return idna.Lookup.ToUnicode(host)")' ./internal/outward/ -run '^TestTheOwnAddressIsKnownInEveryWritingOfAnInternationalName$'
mutate "a call goes out without its signature" internal/automation/outgoing.go \
  's.replace("\"webhook-signature\": strings.Join(signatures, \" \"),", "\"webhook-signature\": strings.Join(signatures[:0], \" \"),")' $app -run '^TestACallOfARuleIsSignedWithItsSecret$'
mutate "the secret that was replaced does not sign beside the new one" internal/automation/outgoing.go \
  's.replace("return append(secrets, rawOld), nil", "return append(secrets, rawOld[:0]), nil")' $app -run '^TestAReplacedSecretSignsBesideTheNewOneForADay$'
mutate "a call goes out unsigned when its secret cannot be read" internal/automation/outgoing.go \
  's.replace("secrets, err := s.signingSecrets(ctx, r.rule.ID)\n\tif err != nil {\n\t\treturn err\n\t}", "secrets, _ := s.signingSecrets(ctx, r.rule.ID)")' $app -run '^TestACallIsNeverSentUnsignedWhenItsSecretCannotBeOpened$'
mutate "a replaced secret signs after its day" internal/automation/outgoing.go \
  's.replace("if old == nil || oldUntil == nil || !s.now().Before(*oldUntil) {", "if old == nil || oldUntil == nil {")' $app -run '^TestAReplacedSecretSignsBesideTheNewOneForADay$'
mutate "a secret sealed for one rule opens for another" internal/automation/outgoing.go \
  's.replace("return \"automation-rule-secret:\" + ruleID", "return \"automation-rule-secret\"")' $app -run '^TestASecretCopiedToAnotherRuleSignsNoCallOfThatRule$'
mutate "a replaced secret is never forgotten" internal/automation/outgoing.go \
  's.replace("WHERE old_until < now()", "WHERE false")' $app -run '^TestTheDailyTaskForgetsAReplacedSecretOnlyAfterItsDay$'
mutate "a failed call keeps the address in its error" internal/automation/outgoing.go \
  's.replace("return apperr.Conflict(\"call_failed\", \"The other server could not be reached.\")", "return err")' ./internal/automation/ -run '^TestAFailedCallNeverCarriesItsAddress$'
mutate "a call that failed because its run ended is called a failure of the other server" internal/automation/outgoing.go \
  's.replace("if ctx.Err() != nil {\n\t\treturn ctx.Err()\n\t}", "")' ./internal/automation/ -run '^TestAFailureOfOurOwnKeepsItsWordsAndTheEndOfTheContextIsTheContexts$'
mutate "a call id changes with every try" internal/automation/outgoing.go \
  's.replace("uuid.NewSHA1(runID, []byte(stepKey)).String()", "uuid.New().String()")' ./internal/automation/ -run '^TestACallIdDependsOnlyOnTheRunAndTheStep$'
mutate "anyone who manages a rule replaces its secret" internal/automation/outgoing.go \
  's.replace("if err := s.requireHolder(ctx, c, r); err != nil {", "if err := s.requireHolder(ctx, c, r); err != nil \x26\x26 false {")' $app -run '^TestOnlyTheHolderReplacesTheSecretOfARule$'
mutate "a take-over leaves the secret of the previous holder" internal/automation/service.go \
  's.replace("\"DELETE FROM automation_secrets WHERE rule_id = $1\"", "\"DELETE FROM automation_secrets WHERE rule_id = $1 AND false\"")' $app -run '^TestATakeOverEndsTheSecretOfTheCalls$'
mutate "the secret of a rule can be made by a token" internal/httpapi/handlers_rules.go \
  's.replace("SessionOnly(manage), on(s.handleRuleSecret)", "manage, on(s.handleRuleSecret)")' $app -run '^TestTheSecretsOfAutomationAreSessionOnlyAndGoThroughApproval$'
mutate "a replacement of the secret does not lock the row of the rule" internal/automation/outgoing.go \
  's.replace("FOR UPDATE`, id, r.OwnerID", "`, id, r.OwnerID")' $app -run '^TestAReplacementThatLostTheRaceToATakeOverWritesNoSecret$'
mutate "a replacement of the secret after a take-over is not refused" internal/automation/outgoing.go \
  's.replace("if errors.Is(err, pgx.ErrNoRows) {\n\t\t\treturn errMoved()\n\t\t}", "")' $app -run '^TestAReplacementThatLostTheRaceToATakeOverWritesNoSecret$'
mutate "the loopback is reached when private addresses are allowed" internal/outward/outward.go \
  's.replace("if o.RefuseLoopback \x26\x26 o.isThisMachineAddress(a) {", "if false \x26\x26 o.isThisMachineAddress(a) {")' ./internal/outward/ -run '^(TestLoopbackAndUnspecifiedAddressesAreRefusedWhateverPrivateSays|TestAConnectionToTheLoopbackIsRefusedAtConnectTimeWhenItIsAskedFor)$'
mutate "options that did not ask for it refuse the loopback too" internal/outward/outward.go \
  's.replace("if o.RefuseLoopback \x26\x26 o.isThisMachineAddress(a) {", "if o.isThisMachineAddress(a) {")' ./internal/outward/ -run '^TestOptionsThatDoNotRefuseTheLoopbackStillReachIt$'
mutate "the calls of rules may reach the loopback" internal/app/app.go \
  's.replace("o.RefuseLoopback = !a.cfg.OutwardAllowLoopbackInTests", "o.RefuseLoopback = false")' $app -run '^TestARuleNeverCallsTheLoopbackWhenPrivateAddressesAreAllowed$'
mutate "the unspecified address is reached" internal/outward/outward.go \
  's.replace("var thisNetwork = []netip.Prefix{netip.MustParsePrefix(\"0.0.0.0/8\"), netip.MustParsePrefix(\"::/96\")}", "var thisNetwork = []netip.Prefix{netip.MustParsePrefix(\"0.0.0.1/32\"), netip.MustParsePrefix(\"::1/128\")}")' ./internal/outward/ -run '^TestLoopbackAndUnspecifiedAddressesAreRefusedWhateverPrivateSays$'
mutate "a loopback address in the mapped form is reached" internal/outward/outward.go \
  's.replace("func isLoopbackOrUnspecified(a netip.Addr) bool {\n\ta = plainAddress(a)\n", "func isLoopbackOrUnspecified(a netip.Addr) bool {\n")' ./internal/outward/ -run '^TestLoopbackAndUnspecifiedAddressesAreRefusedWhateverPrivateSays$'
mutate "a name below localhost is not the machine" internal/outward/outward.go \
  's.replace("host == \"localhost\" || strings.HasSuffix(host, \".localhost\")", "host == \"localhost\"")' ./internal/outward/ -run '^TestTheNamesAndLiteralsOfTheLoopbackAreRefusedWhenPrivateIsAllowed$'
mutate "the names of the loopback are not refused before a call" internal/outward/outward.go \
  's.replace("(s.options.RefuseLoopback \x26\x26 s.options.isThisMachine(host))", "(false \x26\x26 s.options.isThisMachine(host))")' ./internal/outward/ -run '^TestTheNamesAndLiteralsOfTheLoopbackAreRefusedWhenPrivateIsAllowed$'
mutate_web "the trigger of an incoming call is listed in two groups" src/views/rule-definition.ts \
  's.replace("export const ENGINE_TRIGGERS = [\x27schedule\x27];", "export const ENGINE_TRIGGERS = [\x27schedule\x27, \x27incoming\x27];")' src/views/rule-chain/signing-secret.test.ts
mutate_web "a call inside a For each step is not found to need a secret" src/views/rule-chain/signing-secret.tsx \
  's.replace("|| callsAnotherSystem(action.steps ?? [])", "|| false")' src/views/rule-chain/signing-secret.test.ts
# Spec 121, wave AU9: signed incoming calls, their counts and replay store, and the values of a body.
mutate "a signature of another secret verifies" internal/webhooks/verify.go \
  's.replace("if hmac.Equal(got, want) {", "if len(got) == len(want) {")' ./internal/webhooks/ -run '^TestASignatureOfAnotherSecretDoesNotVerify$'
mutate "the body is not part of what is signed" internal/webhooks/verify.go \
  's.replace("mac.Write(body)", "mac.Write(nil)")' ./internal/webhooks/ -run '^TestASignatureOfAnotherIdTimeOrBodyDoesNotVerify$'
mutate "a signature of another scheme verifies" internal/webhooks/verify.go \
  's.replace("encoded, ok := strings.CutPrefix(entry, \"v1,\")", "encoded, ok := entry[min(3, len(entry)):], true")' ./internal/webhooks/ -run '^TestOnlyTheVersionOneSchemeVerifies$'
mutate "every signature of a long header is compared" internal/webhooks/verify.go \
  's.replace("entries = entries[:maxSignatures]", "entries = entries[:len(entries)]")' ./internal/webhooks/ -run '^TestASignaturePastTheFirstEightIsNotRead$'
mutate "only the first secret verifies" internal/webhooks/verify.go \
  's.replace("for _, want := range wanted {", "for _, want := range wanted[:1] {")' ./internal/webhooks/ -run '^TestAnyOfTheSecretsVerifiesAnyOfTheSignatures$'
mutate "the calls of a network address count on one node only" internal/httpapi/handlers_hooks.go \
  's.replace("err := s.deps.Automation.CountHookCaller(r.Context(), key)", "err := error(nil)\n\t\t_ = key")' $app -run '^TestTheCallsOfANetworkAddressCountOnEveryNode$'
mutate "a network address past its count is let through" internal/automation/incoming.go \
  's.replace("if calls > CallsPerNetworkAddress {", "if calls > 10*CallsPerNetworkAddress {")' $app -run '^TestTheCallsOfANetworkAddressCountOnEveryNode$'
mutate "a body too large is read whole" internal/httpapi/handlers_hooks.go \
  's.replace("io.ReadAll(http.MaxBytesReader(w, r.Body, automation.MaxHookBody))", "io.ReadAll(r.Body)")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "a body too large is answered otherwise" internal/httpapi/handlers_hooks.go \
  's.replace("if err != nil {\n\t\trefuseCall(w)", "if err != nil {\n\t\tw.WriteHeader(http.StatusRequestEntityTooLarge)")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "an unsigned flood of an address is not bounded" internal/automation/incoming.go \
  's.replace("if h.received > ReceivedPerAddress {", "if false {")' $app -run '^TestAnUnsignedFloodIsBoundedBeforeTheSignature$'
mutate "the address of a rule that is off counts its calls" internal/automation/incoming.go \
  's.replace("r.id = h.rule_id AND r.enabled", "r.id = h.rule_id")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "an id with a dot is let through" internal/automation/incoming.go \
  's.replace("c < 0x21 || c > 0x7e || c == \x27.\x27", "c < 0x21 || c > 0x7e")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "an id is kept no longer than the tolerance on both sides" internal/automation/incoming.go \
  's.replace("hookSeenFor = 2*hookTolerance + 5*time.Minute", "hookSeenFor = 2*hookTolerance")' $app -run '^TestAnIdIsRefusedForFifteenMinutesWhateverTheCleanUp$'
mutate "a call does not take its rule" internal/automation/incoming.go \
  's.replace("WHERE id = $1 AND enabled FOR NO KEY UPDATE", "WHERE id = $1 AND enabled")' $app -run '^(TestANewAddressMadeDuringACallLeavesBothWhole|TestARuleChangedWhileACallWaitsIsNotStarted)$'
mutate "a call starts a rule switched off while it waited" internal/automation/incoming.go \
  's.replace("WHERE id = $1 AND enabled FOR NO KEY UPDATE", "WHERE id = $1 FOR NO KEY UPDATE")' $app -run '^TestARuleChangedWhileACallWaitsIsNotStarted$'
mutate "a call to an address that ended fails" internal/automation/incoming.go \
  's.replace("WHERE id = $1 AND secret IS NOT NULL RETURNING accepted_minute`, address).Scan(\x26accepted)\n\tif errors.Is(err, pgx.ErrNoRows) {", "WHERE id = $1 AND secret IS NOT NULL RETURNING accepted_minute`, address).Scan(\x26accepted)\n\tif false {")' $app -run '^TestACallWhoseRuleOrAddressWentWhileItWaitedIsRefused$'
mutate "a call to a rule deleted while it waited fails" internal/automation/incoming.go \
  's.replace("FOR NO KEY UPDATE\", id).\n\t\tScan(\x26paused)\n\tif errors.Is(err, pgx.ErrNoRows) {", "FOR NO KEY UPDATE\", id).\n\t\tScan(\x26paused)\n\tif false {")' $app -run '^TestACallWhoseRuleOrAddressWentWhileItWaitedIsRefused$'
mutate "a node takes any number of incoming calls" internal/httpapi/handlers_hooks.go \
  's.replace(" || !s.hookCallsAll.allow(hookNodeKey) {", " {")' ./internal/httpapi/ -run '^TestANodeRefusesAFloodFromManyNetworkAddressesBeforeTheDatabase$'
mutate "one network address uses up the count of the node" internal/httpapi/handlers_hooks.go \
  's.replace("!s.hookCallsByAddress.allow(addressKey(metaFrom(r).IP)) || !s.hookCallsAll.allow(hookNodeKey)", "!s.hookCallsAll.allow(hookNodeKey) || !s.hookCallsByAddress.allow(addressKey(metaFrom(r).IP))")' ./internal/httpapi/ -run '^TestANodeRefusesOneNetworkAddressBeforeItCountsForTheNode$'
mutate "a node takes any number of calls for one address" internal/httpapi/handlers_hooks.go \
  's.replace("if !s.hookCallsByHook.allow(address) {", "if false {")' $app -run '^TestANodeCountsTheCallsOfAnAddressBeforeTheDatabase$'
mutate "an address written otherwise counts apart" internal/httpapi/handlers_hooks.go \
  's.replace("err != nil || id.String() != address {", "err != nil || id.String() == \"\" {")' ./internal/httpapi/ -run '^TestANodeCountsTheCallsOfOneSignedAddress$'
mutate "a manager who does not hold the rule sees its address" internal/automation/service.go \
  's.replace("if r.YouHold \x26\x26 r.Definition.Trigger.Kind == TriggerIncoming {", "if r.Definition.Trigger.Kind == TriggerIncoming {")' $app -run '^TestOnlyTheHolderSeesTheAddressOfARule$'
mutate "a run that waits loses the values it runs on" internal/automation/service.go \
  's.replace("WHERE context ? \x27hook\x27 AND NOT (\"+runUnderWay+\") AND", "WHERE context ? \x27hook\x27 AND")' $app -run '^TestARunThatHasNotEndedKeepsTheValuesOfItsBody$'
mutate "a run left twice keeps the values of its body" internal/automation/run.go \
  's.replace("finished_at = now(), context = context - \x27hook\x27 WHERE id = $1\",\n\t\trunID, reportInterrupted)", "finished_at = now() WHERE id = $1\",\n\t\trunID, reportInterrupted)")' $app -run '^TestARunLeftTwiceLosesTheValuesOfItsBody$'
mutate "a fault while a call starts its run is a refusal" internal/automation/incoming.go \
  's.replace("\treturn pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {\n\t\tr, paused, err := s.calledRule", "\tif err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {\n\t\tr, paused, err := s.calledRule").replace("uuid.NewSHA1(h.id, []byte(call.MessageID)), rc)\n\t})\n}", "uuid.NewSHA1(h.id, []byte(call.MessageID)), rc)\n\t}); err != nil {\n\t\treturn ErrCallRefused\n\t}\n\treturn nil\n}")' $app -run '^TestAFaultWhileACallTellsTheHolderIsNoRefusal$'
mutate "a call asks the switch of its space on a second connection" internal/automation/incoming.go \
  's.replace("allowed, err := s.spaceAllowsRules(ctx, tx, rc)", "allowed, err := s.spaceAllowsRules(ctx, s.Pool, rc)")' $app -run '^TestACallNeedsOneConnectionAtATime$'
mutate "a call from the future is let through" internal/automation/incoming.go \
  's.replace("off > hookTolerance || off < -hookTolerance", "off > hookTolerance")' $app -run '^TestALateCallStartsNothingAndAFreshOneDoes$'
mutate "a time written otherwise than the signer writes it is let through" internal/automation/incoming.go \
  's.replace("strconv.FormatInt(seconds, 10) != call.Timestamp || seconds < 0", "seconds < 0")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "an id with a space is let through" internal/automation/incoming.go \
  's.replace("c < 0x21 || c > 0x7e", "c < 0x20 || c > 0x7e")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "an id of any length is let through" internal/automation/incoming.go \
  's.replace("len(id) > maxMessageIDBytes", "len(id) > 4*maxMessageIDBytes")' $app -run '^TestEveryRefusalLooksTheSame$'
mutate "a replaced secret verifies after its day" internal/automation/incoming.go \
  's.replace("if h.oldSecret == nil || h.oldUntil == nil || !s.now().Before(*h.oldUntil) {", "if h.oldSecret == nil || h.oldUntil == nil {")' $app -run '^TestANewSecretKeepsTheAddressAndANewAddressEndsTheOldOne$'
mutate "a body that is not JSON starts a run" internal/automation/incoming.go \
  's.replace("if !json.Valid(call.Body) {", "if !json.Valid(call.Body) \x26\x26 false {")' $app -run '^TestABodyThatIsNotJSONStartsNothingEvenWithoutFields$'
mutate "a repeated id starts a run" internal/automation/incoming.go \
  's.replace("if tag.RowsAffected() == 0 {", "if tag.RowsAffected() == 0 \x26\x26 false {")' $app -run '^TestARepeatedIdStartsNothing$'
mutate "an id is forgotten by the clean-up within its fifteen minutes" internal/automation/incoming.go \
  's.replace("s.message_id = e.message_id`, hookSeenFor.Seconds())", "s.message_id = e.message_id`, 60)")' $app -run '^TestAnIdIsRefusedForFifteenMinutesWhateverTheCleanUp$'
mutate "a flood of signed calls is not bounded" internal/automation/incoming.go \
  's.replace("if accepted > acceptedPerAddress {", "if false {")' $app -run '^TestAFloodIsRefusedWithoutPausingTheRule$'
mutate "a paused rule starts a run" internal/automation/incoming.go \
  's.replace("if paused || !allowed {", "if (paused \x26\x26 false) || !allowed {")' $app -run '^(TestAPausedRuleAnswersOnlyAGoodCallAndStartsNothing|TestARuleChangedWhileACallWaitsIsNotStarted)$'
mutate "a secret sealed for one address opens for another" internal/automation/incoming.go \
  's.replace("return \"automation-hook-secret:\" + addressID", "return \"automation-hook-secret\"")' $app -run '^TestASecretCopiedToAnotherAddressVerifiesNoCallThere$'
mutate "a new address keeps the old one" internal/automation/incoming.go \
  's.replace("if address != nil \x26\x26 choice == keepAddress {", "if address != nil {")' $app -run '^TestANewSecretKeepsTheAddressAndANewAddressEndsTheOldOne$'
mutate "an unsigned address cannot replace a signed one that was called" internal/automation/service.go \
  's.replace("if err := forgetSeenCalls(ctx, tx, id); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestAnUnsignedAddressEndsASignedOneThatWasCalled$'
mutate "the values of a body stay in the run after it ends" internal/automation/run.go \
  's.replace("context = context - \x27hook\x27 WHERE id = $1", "context = context WHERE id = $1")' $app -run '^TestABodyValueFillsTheTextOfAStepAndLeavesTheRun$'
mutate "a call starts a rule whose trigger is no longer incoming" internal/automation/incoming.go \
  's.replace("if r.Definition.Trigger.Kind != TriggerIncoming {\n\t\treturn Rule{}, false, ErrCallRefused", "if false {\n\t\treturn Rule{}, false, ErrCallRefused")' $app -run '^(TestACallToARuleWithAnotherTriggerStartsNothing|TestARuleChangedWhileACallWaitsIsNotStarted)$'
mutate "a placeholder stands in the address of a call" internal/automation/values.go \
  's.replace("for _, name := range placeholdersIn(s.action.Address) {", "for _, name := range placeholdersIn(\"\") {")' ./internal/automation/ -run '^TestNoPlaceholderInTheAddressOfACall$'
mutate "a field the trigger does not name is a value" internal/automation/values.go \
  's.replace("return hookValue(field), slices.Contains(o.hook, field)", "return hookValue(field), true")' ./internal/automation/ -run '^TestOnlyTheFieldsTheTriggerNamesAreValues$'
mutate "a condition judges a value of a body" internal/automation/values.go \
  's.replace("return outlook{have: d.baseSubjects(inSpace)}\n", "return outlook{have: d.baseSubjects(inSpace), hook: d.hookFields()}\n")' ./internal/automation/ -run '^TestAConditionIsNotOfferedAValueOfABody$'
mutate "a rule with fields of a body is of the first format" internal/automation/format.go \
  's.replace("format = max(format, hookFieldsFormat)", "format = max(format, 1)")' ./internal/automation/ -run '^TestARuleWithFieldsOfABodyIsOfTheSecondFormat$'
mutate "another trigger takes fields of a body" internal/automation/hook_fields.go \
  's.replace("if t.Kind != TriggerIncoming {", "if false {")' ./internal/automation/ -run '^TestAnotherTriggerGivesNoValuesOfABody$'
mutate "a rule takes any number of fields of a body" internal/automation/hook_fields.go \
  's.replace("if len(t.Fields) > maxHookFields {", "if false {")' $app -run '^TestTheFieldsOfABodyAreChecked$'
mutate "two fields of a body share a name" internal/automation/hook_fields.go \
  's.replace("case seen[f.Name]:", "case false:")' $app -run '^TestTheFieldsOfABodyAreChecked$'
mutate "a pointer reads its escapes in the wrong order" internal/automation/hook_fields.go \
  's.replace("strings.ReplaceAll(strings.ReplaceAll(part, \"~1\", \"/\"), \"~0\", \"~\")", "strings.ReplaceAll(strings.ReplaceAll(part, \"~0\", \"~\"), \"~1\", \"/\")")' ./internal/automation/ -run '^TestAPointerReadsItsEscapesInTheOrderOfTheRFC$'
mutate "an index of an array with a leading zero names an item" internal/automation/hook_fields.go \
  's.replace("(len(token) > 1 \x26\x26 token[0] == \x270\x27)", "false")' ./internal/automation/ -run '^TestAPointerNamesNothingThatIsNotThere$'
mutate "a number of a body loses the digits it was sent with" internal/automation/hook_fields.go \
  's.replace("\tdec.UseNumber()\n", "")' ./internal/automation/ -run '^TestABodyValueIsTextNumberOrWordAndAnythingElseIsEmpty$'
mutate "a value of a body is not cut" internal/automation/hook_fields.go \
  's.replace("out[f.Name] = clipValue(textOf(found))", "out[f.Name] = textOf(found)")' ./internal/automation/ -run '^TestABodyValueIsCutToTheLengthOfAValue$'
mutate_web "a rule takes a field past the most the server allows" src/views/rule-chain/hook-fields.ts \
  's.replace("return fields.length < MAX_BODY_FIELDS ? [...fields, { name: \x27\x27, path: \x27\x27 }] : fields;", "return [...fields, { name: \x27\x27, path: \x27\x27 }];")' src/views/rule-chain/hook-fields.test.ts
mutate_web "removing the last field leaves an empty list" src/views/rule-chain/hook-fields.ts \
  's.replace("return rest.length > 0 ? rest : undefined;", "return rest;")' src/views/rule-chain/hook-fields.test.ts
mutate "a sweep that ended keeps the values of its body" internal/automation/sweep_run.go \
  's.replace("finished_at = now(),\n\t\t\tcontext = context - \x27hook\x27\n", "finished_at = now()\n")' $app -run '^TestASweepStartedByACallLosesTheValuesOfItsBodyWhenItEnds$'
# Wave FX18: the worker backs up for an upgrade that waits for a backup, and no duty of a round
# can stop the backups for good.
mutate "the worker makes no backup for an upgrade that waits for one" internal/worker/loop.go \
  's.replace("if !errors.Is(err, ErrBackupBeforeUpgrade) {", "if true {")' ./internal/worker/ -run '^TestAnUpgradeThatWaitsForABackupGetsOneFromTheWorkerAtOnce$'
mutate "the worker makes a backup for any failed migration" internal/worker/loop.go \
  's.replace("if !errors.Is(err, ErrBackupBeforeUpgrade) {", "if err == nil {")' ./internal/worker/ -run '^TestAnotherFailedMigrationMakesNoBackup$'
mutate "a failed backup before an upgrade is tried again every round" internal/worker/loop.go \
  's.replace("l.upgradeBackupRetryAt = now.Add(l.waitAfterBackup())", "l.upgradeBackupRetryAt = now")' ./internal/worker/ -run '^(TestAFailedBackupBeforeAnUpgradeWaitsAWholeInterval|TestAnUpgradeThatStillWaitsAfterItsBackupBacksUpOnlyOncePerInterval)$'
mutate "the worker does not migrate after the backup it made" internal/worker/loop.go \
  's.replace("\terr = l.Duties.Migrate(ctx)\n\tif errors.Is(err, ErrBackupBeforeUpgrade) {", "\terr = nil\n\tif errors.Is(err, ErrBackupBeforeUpgrade) {")' ./internal/worker/ -run '^TestAnUpgradeThatWaitsForABackupGetsOneFromTheWorkerAtOnce$'
mutate "a quick duty of a round may take for ever" internal/worker/loop.go \
  's.replace("\tctx, cancel := context.WithTimeout(ctx, limit)\n\tdefer cancel()\n\treturn duty(ctx)", "\treturn duty(ctx)")' ./internal/worker/ -run '^TestAQuickDutyThatHangsDoesNotHoldTheBackup$'
mutate "a backup that hangs is never ended" internal/worker/loop.go \
  's.replace("ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cmp.Or(l.BackupLimit, BackupAtMost))\n\tdefer cancel()\n\treturn l.Duties.Backup(ctx, reason, keep)", "ctx = context.WithoutCancel(ctx)\n\treturn l.Duties.Backup(ctx, reason, keep)")' ./internal/worker/ -run '^TestABackupThatHangsEndsAtItsLimit$'
mutate "a refusal with another problem beside the backup is marked for a backup" cmd/kenwerk/worker_run.go \
  's.replace("slices.Equal(refused.Kinds(), []app.ProblemKind{app.ProblemBackup})", "slices.Contains(refused.Kinds(), app.ProblemBackup)")' ./cmd/kenwerk/ -run '^TestOnlyARefusalForABackupAloneIsMarkedForABackup$'
mutate "the worker waits for the migration lock for ever" cmd/kenwerk/worker_run.go \
  's.replace("o.LockWait = cmp.Or(d.lockWait, worker.RoundAtMost)", "o.LockWait = cmp.Or(0, worker.RoundAtMost)")' ./cmd/kenwerk/ -run '^TestARoundDoesNotWaitForEverForTheMigrationLock$'
mutate "the wait for a master.key is not said" cmd/kenwerk/worker_run.go \
  's.replace("d.log.Info(\"no backup is made until the server has written its master.key\", \"file\", d.cfg.KeyFile())", "_ = d.cfg.KeyFile()")' ./cmd/kenwerk/ -run '^TestTheFirstBackupWaitsForTheServersMasterKey$'
mutate "the backup service gives the lock wait to no migration" internal/app/tend.go \
  's.replace("db.Options{Log: o.Log, Check: check, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}", "db.Options{Log: o.Log, Check: check, SetupAtMost: o.SetupAtMost}")' $app -run '^TestTheBackupServiceGivesUpWaitingForTheMigrationLockAfterItsLockWait$'
mutate "a lock that the caller gave up on is taken for a busy one" internal/db/migrate.go \
  's.replace("if err != nil \x26\x26 ctx.Err() == nil \x26\x26 waiting.Err() != nil {", "if err != nil \x26\x26 waiting.Err() != nil {")' ./internal/db/ -run '^TestARunWaitsForTheMigrationLockOnlyAsLongAsItMay$'
mutate "a busy migration lock is not told apart from another error" internal/db/migrate.go \
  's.replace("\t\treturn ErrMigrationLockBusy\n", "\t\treturn err\n")' ./internal/db/ -run '^TestARunWaitsForTheMigrationLockOnlyAsLongAsItMay$'
mutate "the automation service is wired without the application's logger" internal/app/app.go \
  's.replace("Origin: cfg.PublicOrigin(), Log: a.log})", "Origin: cfg.PublicOrigin()})")' $app -run '^TestTheAutomationServiceLogsToTheApplicationLog$'
mutate "the way on names a command that Compose does not run" internal/app/upgrade.go \
  's.replace("const composeMigrate = \"docker compose run --rm --entrypoint kenwerk backup migrate\"", "const composeMigrate = \"docker compose run --rm backup migrate\"")' $app -run '^(TestTheWaysOnNameTheCommandThatMigratesInCompose|TestTheBackupServiceWaitsForABackupBeforeAnUpgrade)$'
mutate "the refusal without an owner names a command that Compose does not run" cmd/kenwerk/worker.go \
  's.replace("docker compose run --rm --entrypoint kenwerk backup migrate\")", "docker compose run --rm backup migrate\")")' ./cmd/kenwerk/ -run '^TestMigrateWithoutTheOwnerNamesTheCommandThatWorks$'
mutate "the Fargate task is cut at thirty seconds" deploy/aws/kenwerk.yaml \
  's.replace("StopTimeout: 120", "StopTimeout: 30")' $app -run '^TestTheAWSTemplateGivesTheWorkerAsLongToStopAsFargateAllows$'
mutate "the Container Apps replica is cut at thirty seconds" deploy/azure/main.bicep \
  's.replace("terminationGracePeriodSeconds: 600", "terminationGracePeriodSeconds: 30")' $app -run '^TestTheAzureTemplateGivesTheWorkerAsLongToStopAsContainerAppsAllows$'
# Wave FX18, second round: a backup the console was not told of, an upgrade that still waits after
# its backup, the time of the steps before the migration lock, and the machine's own addresses.
mutate "a backup that could not be reported is called a success" internal/worker/backup.go \
  's.replace("\tif rerr != nil {\n\t\t// The backup is whole and noted;", "\tif false {\n\t\t// The backup is whole and noted;")' ./internal/worker/ -run '^TestABackupThatCannotBeReportedSaysSo$'
mutate "the worker backs up again at once after a backup nobody was told of" internal/worker/loop.go \
  's.replace("order.Reason != backups.ReasonRequest && now.Before(l.unreportedUntil) {", "order.Reason != backups.ReasonRequest && false {")' ./internal/worker/ -run '^TestABackupTheConsoleWasNotToldOfIsNotMadeAgainAtOnce$'
mutate "a request of an administrator waits for the hold after a backup nobody was told of" internal/worker/loop.go \
  's.replace("order.Reason != backups.ReasonRequest && now.Before(l.unreportedUntil) {", "(order.Reason != backups.ReasonRequest || true) && now.Before(l.unreportedUntil) {")' ./internal/worker/ -run '^TestABackupAnAdministratorAskedForIsMadeDuringTheHoldAfterABackupNobodyWasToldOf$'
mutate "the worker waits no time after a backup nobody was told of" internal/worker/loop.go \
  's.replace("l.unreportedUntil = now.Add(l.waitAfterBackup())", "l.unreportedUntil = now")' ./internal/worker/ -run '^TestABackupTheConsoleWasNotToldOfIsNotMadeAgainAtOnce$'
mutate "the round after a backup nobody was told of is at once" internal/worker/loop.go \
  's.replace("\t\treturn RoundAtMost\n\tcase err != nil:", "\t\treturn 0\n\tcase err != nil:")' ./internal/worker/ -run '^TestABackupTheConsoleWasNotToldOfIsNotMadeAgainAtOnce$'
mutate "a backup nobody was told of is a failed backup for an upgrade" internal/worker/loop.go \
  's.replace("if !l.holdOrdersAfterUnreported(now, backupErr) \x26\x26 backupErr != nil {", "if backupErr != nil {")' ./internal/worker/ -run '^TestAnUpgradeBackupTheConsoleWasNotToldOfLetsTheUpgradeGoOn$'
mutate "an upgrade backup nobody was told of is followed by another at the console's order" internal/worker/loop.go \
  's.replace("if !l.holdOrdersAfterUnreported(now, backupErr) \x26\x26 backupErr != nil {", "if backupErr != nil \x26\x26 !errors.Is(backupErr, ErrNotReported) {")' ./internal/worker/ -run '^TestAnUpgradeBackupTheConsoleWasNotToldOfIsNotFollowedByAnotherAtTheConsolesOrder$'
mutate "the wait after a backup nobody was told of is shorter than a round" internal/worker/loop.go \
  's.replace("return max(l.Interval, RoundAtMost)", "return l.Interval")' ./internal/worker/ -run '^TestTheWaitAfterABackupNobodyWasToldOfIsNeverShorterThanARound$'
mutate "backup once ends badly for a backup that was made but not reported" cmd/kenwerk/worker_start.go \
  's.replace("\tif errors.Is(err, worker.ErrNotReported) {\n\t\treturn nil\n\t}\n\treturn err\n}", "\treturn err\n}")' ./cmd/kenwerk/ -run '^TestBackupOnceEndsWellWhenTheBackupWasMadeButNotReported$'
mutate "a backup nobody was told of is a failed backup on the worker's own interval" internal/worker/loop.go \
  's.replace("err != nil \x26\x26 !errors.Is(err, ErrNotReported) {\n\t\tl.Log.Warn(\"the backup failed; the next try", "err != nil {\n\t\tl.Log.Warn(\"the backup failed; the next try")' ./internal/worker/ -run '^TestABackupOnTheWorkersOwnIntervalThatCouldNotBeReportedIsNoFailure$'
mutate "an upgrade that still waits is not told as an error" internal/worker/loop.go \
  's.replace("l.Log.Error(\"the check before the upgrade does not see", "l.Log.Warn(\"the check before the upgrade does not see")' ./internal/worker/ -run '^TestAnUpgradeThatStillWaitsAfterItsBackupBacksUpOnlyOncePerInterval$'
mutate "a safety backup nobody was told of stops a restore" cmd/kenwerk/worker_run.go \
  's.replace("if errors.Is(err, worker.ErrNotReported) {\n\t\treturn nil\n\t}", "")' ./cmd/kenwerk/ -run '^TestARestoreGoesOnWithASafetyBackupThatWasNotReported$'
mutate "a backup age shorter than a backup takes is taken" internal/config/config.go \
  's.replace("case d < shortestUpgradeBackupMaxAge:", "case false:")' ./internal/config/ -run '^TestABackupAgeForAnUpgradeShorterThanABackupTakesIsRefused$'
mutate "a backup age of exactly the shortest is refused" internal/config/config.go \
  's.replace("case d < shortestUpgradeBackupMaxAge:", "case d <= shortestUpgradeBackupMaxAge:")' ./internal/config/ -run '^TestABackupAgeForAnUpgradeShorterThanABackupTakesIsRefused$'
mutate "a run waits for a connection for ever" internal/db/migrate.go \
  's.replace("\tif limit > 0 {\n\t\tvar cancel context.CancelFunc\n\t\tctx, cancel = context.WithTimeout(ctx, limit)\n\t\tdefer cancel()\n\t}\n\tconn, err := pool.Acquire(ctx)", "\tconn, err := pool.Acquire(ctx)")' ./internal/db/ -run '^TestARunThatCannotGetAConnectionGivesUpAfterItsSetupTime$'
mutate "a session whose unlock failed goes back to the pool" internal/db/migrate.go \
  's.replace("if raw := s.Hijack(); raw != nil {", "if raw := (*pgx.Conn)(nil); raw != nil {")' ./internal/db/ -run '^TestASessionThatMayStillHoldTheMigrationLockLeavesThePool$'
mutate "a session that lost the lock is taken from the pool and left open" internal/db/migrate.go \
  's.replace("_ = raw.Close(closing)", "_ = closing")' ./internal/db/ -run '^TestASessionThatLostTheMigrationLockIsClosedAndNotKeptByThePool$'
mutate "a session whose unlock found no lock goes back to the pool" internal/db/migrate.go \
  's.replace("err == nil \x26\x26 released {", "err == nil {")' ./internal/db/ -run '^TestASessionThatMayStillHoldTheMigrationLockLeavesThePool$'
mutate "the unlock is cut short by the end of the run" internal/db/migrate.go \
  's.replace("context.WithTimeout(context.WithoutCancel(ctx), limit)\n\tdefer cancel()\n\tvar released bool", "context.WithTimeout(ctx, limit)\n\tdefer cancel()\n\tvar released bool")' ./internal/db/ -run '^TestTheMigrationLockIsLetGoAlsoAfterTheRunWasCancelled$'
mutate "the unlock may take for ever" internal/db/migrate.go \
  's.replace("ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)\n\tdefer cancel()\n\tvar released bool", "ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))\n\tdefer cancel()\n\tvar released bool")' ./internal/db/ -run '^TestASessionThatMayStillHoldTheMigrationLockLeavesThePool$'
mutate "the backup service reads the state of the database without a limit" internal/app/tend.go \
  's.replace("\tctx, cancel := limited(ctx, limit)\n\tdefer cancel()\n\treturn db.Status(ctx, owner, migs)", "\treturn db.Status(ctx, owner, migs)")' $app -run '^TestTheBackupServiceGivesUpReadingTheStateOfTheDatabaseAfterItsSetupTime$'
mutate "the backup service gives the setup time to no migration" internal/app/tend.go \
  's.replace("db.Options{Log: o.Log, Check: check, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}", "db.Options{Log: o.Log, Check: check, LockWait: o.LockWait}")' $app -run '^TestTheExpandMigrationsRunWithTheCheckAndBothLimits$'
mutate "the contract migrations get no setup time" internal/app/tend.go \
  's.replace("db.Options{IncludeContract: true, Log: o.Log, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}", "db.Options{IncludeContract: true, Log: o.Log, LockWait: o.LockWait}")' $app -run '^TestTheContractMigrationsRunWithoutACheckAndWithBothLimits$'
mutate "the contract migrations get no lock wait" internal/app/tend.go \
  's.replace("db.Options{IncludeContract: true, Log: o.Log, LockWait: o.LockWait, SetupAtMost: o.SetupAtMost}", "db.Options{IncludeContract: true, Log: o.Log, SetupAtMost: o.SetupAtMost}")' $app -run '^TestTheContractMigrationsRunWithoutACheckAndWithBothLimits$'
mutate "the contract migrations run the check before an upgrade" internal/app/tend.go \
  's.replace("db.Options{IncludeContract: true, Log: o.Log, LockWait", "db.Options{IncludeContract: true, Log: o.Log, Check: func(context.Context, db.Conn) error { return nil }, LockWait")' $app -run '^TestTheContractMigrationsRunWithoutACheckAndWithBothLimits$'
mutate "the expand migrations also run the contract ones" internal/app/tend.go \
  's.replace("db.Options{Log: o.Log, Check: check, LockWait", "db.Options{IncludeContract: true, Log: o.Log, Check: check, LockWait")' $app -run '^TestTheExpandMigrationsRunWithTheCheckAndBothLimits$'
mutate "the worker gives the setup time to no round" cmd/kenwerk/worker_run.go \
  's.replace("\to.SetupAtMost = d.setupAtMost()\n", "")' ./cmd/kenwerk/ -run '^TestARoundDoesNotWaitForEverForAConnectionToTheDatabase$'
mutate "the setup time of a round is not a quick duty's" cmd/kenwerk/worker_run.go \
  's.replace("cmp.Or(d.setupLimit, worker.DutyAtMost)", "cmp.Or(d.setupLimit, 0)")' ./cmd/kenwerk/ -run '^TestARoundDoesNotWaitForEverForAConnectionToTheDatabase$'
mutate "an address of the machine's own interfaces is reached" internal/outward/outward.go \
  's.replace("\treturn own\n}", "\t_ = own\n\treturn false\n}")' ./internal/outward/ -run '^TestTheAddressesOfTheMachinesOwnInterfacesAreRefusedWhateverPrivateSays$'
mutate "a literal address of the machine is called when it is written in an address" internal/outward/outward.go \
  's.replace("return err == nil \x26\x26 o.isThisMachineAddress(a)", "return err == nil \x26\x26 isLoopbackOrUnspecified(a)")' ./internal/outward/ -run '^TestALiteralAddressOfTheMachineIsRefusedAsAnAddressToCall$'
mutate "the rest of this network is reached" internal/outward/outward.go \
  's.replace("var thisNetwork = []netip.Prefix{netip.MustParsePrefix(\"0.0.0.0/8\"), netip.MustParsePrefix(\"::/96\")}", "var thisNetwork = []netip.Prefix{}")' ./internal/outward/ -run '^TestTheWholeOfTheThisNetworkRangesIsRefusedWhateverPrivateSays$'
mutate "the compatible range of IPv6 is reached" internal/outward/outward.go \
  's.replace("netip.MustParsePrefix(\"::/96\")}", "netip.MustParsePrefix(\"::/128\")}")' ./internal/outward/ -run '^(TestTheWholeOfTheThisNetworkRangesIsRefusedWhateverPrivateSays|TestALiteralAddressOfTheMachineIsRefusedAsAnAddressToCall)$'
mutate "the addresses of the machine are never read again" internal/outward/machine.go \
  's.replace("o.set == nil || o.now().Sub(o.readAt) >= ownAddressesFresh", "o.set == nil")' ./internal/outward/ -run '^TestTheAddressesOfTheMachineAreReadAgainAfterAMinute$'
mutate "the addresses of the machine are read at every call" internal/outward/machine.go \
  's.replace("o.set == nil || o.now().Sub(o.readAt) >= ownAddressesFresh", "true")' ./internal/outward/ -run '^TestTheAddressesOfTheMachineAreReadAgainAfterAMinute$'
mutate "a call is let through before the machine's addresses were read" internal/outward/machine.go \
  's.replace("\tif o.set == nil {\n\t\treturn true, o.unread\n\t}", "\tif o.set == nil {\n\t\treturn false, o.unread\n\t}")' ./internal/outward/ -run '^TestWhenTheMachinesAddressesCannotBeReadNothingIsLetThroughUntilTheyAre$'
mutate "a call refused for want of the machine's addresses does not say why" internal/outward/outward.go \
  's.replace("if unread != nil \x26\x26 o.Log != nil {", "if false {")' ./internal/outward/ -run '^TestACallRefusedForWantOfTheMachinesAddressesSaysWhy$'
mutate "a failed read of the machine's addresses forgets the last answer" internal/outward/machine.go \
  's.replace("\t\to.unread = err\n\t\treturn\n", "\t\to.unread = err\n\t\to.set = nil\n\t\treturn\n")' ./internal/outward/ -run '^TestWhenTheMachinesAddressesCannotBeReadNothingIsLetThroughUntilTheyAre$'
mutate "the zone of an address makes it another address" internal/outward/machine.go \
  's.replace("return a.Unmap().WithZone(\"\")", "return a.Unmap()")' ./internal/outward/ -run '^TestTheAddressesOfTheMachinesOwnInterfacesAreRefusedWhateverPrivateSays$'
mutate "the mapped form of an address of the machine is another address" internal/outward/machine.go \
  's.replace("return a.Unmap().WithZone(\"\")", "return a.WithZone(\"\")")' ./internal/outward/ -run '^TestTheAddressesOfTheMachinesOwnInterfacesAreRefusedWhateverPrivateSays$'
mutate "the Container Apps JSON is cut at thirty seconds" deploy/azure/azuredeploy.json \
  's.replace("\"terminationGracePeriodSeconds\": 600", "\"terminationGracePeriodSeconds\": 30")' $app -run '^TestTheAzureTemplateGivesTheWorkerAsLongToStopAsContainerAppsAllows$'
mutate "the event webhooks may reach the machine itself" internal/app/app.go \
  's.replace("a.identity, outward.NewService(a.pools, a.ruleCallOptions()), a.keyring, a.notify)", "a.identity, a.outward, a.keyring, a.notify)")' $app -run '^(TestAnEventWebhookCannotBeMadeForThisMachineWhenPrivateAddressesAreAllowed|TestAnEventWebhookStoredForThisMachineIsNotDelivered)$'
# Spec 122, wave PF2e: "recent" reads a window of the newest versions, and widens it only when the
# window cannot give the first items of the whole feed.
mutate "the first step of recent reads every version" internal/feed/feed.go \
  's.replace("ORDER BY created_at DESC LIMIT $9) v", "ORDER BY created_at DESC LIMIT $9 + 100000000) v")' ./internal/feed/ -run '^TestTheFirstStepOfRecentStaysInItsWindowOnManyVersions$'
mutate "a window that cannot fill the page is taken as the whole feed" internal/feed/recent.go \
  's.replace("return len(items) == a.Limit \x26\x26 items[len(items)-1].At.After(floor), nil", "return true, nil")' ./internal/feed/ -run '^TestRecentWidensWhenTheNewestVersionsAreOfPagesTheReaderCannotSee$'
mutate "versions of one moment settle a page of the feed" internal/feed/recent.go \
  's.replace("items[len(items)-1].At.After(floor)", "!items[len(items)-1].At.Before(floor)")' ./internal/feed/ -run '^TestRecentDoesNotSettleOnVersionsOfOneMoment$'
mutate "the cursor is left out of the window of recent" internal/feed/feed.go \
  's.replace("created_at <= COALESCE($3::timestamptz, \x27infinity\x27) ORDER BY created_at DESC LIMIT $9) v", "true ORDER BY created_at DESC LIMIT $9) v")' ./internal/feed/ -run '^TestRecentReadsDeepPagesFromItsFirstStep$'
mutate "the end of the window ignores the cursor" internal/feed/recent.go \
  's.replace("WHERE created_at <= COALESCE($1::timestamptz, \x27infinity\x27) ORDER BY created_at DESC OFFSET", "WHERE true ORDER BY created_at DESC OFFSET")' ./internal/feed/ -run '^TestRecentReadsDeepPagesFromItsFirstStep$'
mutate "a window that holds every version is not known to" internal/feed/recent.go \
  's.replace("if errors.Is(err, pgx.ErrNoRows) {\n\t\treturn true, nil", "if errors.Is(err, pgx.ErrNoRows) {\n\t\treturn false, nil")' ./internal/feed/ -run '^TestRecentReadsDeepPagesFromItsFirstStep$'
mutate "recent never reads every version when its windows fail" internal/feed/recent.go \
  's.replace("items, err := s.collect(ctx, query, a.list()...)\n\treturn items, boundedSteps + 1, err", "_ = query\n\treturn nil, boundedSteps + 1, nil")' ./internal/feed/ -run '^TestRecentWidensWhenTheNewestVersionsAreOfPagesTheReaderCannotSee$'
mutate "recent does not widen its window" internal/feed/recent.go \
  's.replace("window *= widenFactor", "window *= 1")' ./internal/feed/ -run '^TestRecentWidensWhenTheNewestVersionsAreOfPagesTheReaderCannotSee$'
# Fixes after the review of PF2e (spec 122, D13 and D14): one snapshot for the two reads of a
# step, no items for a page of none, no widening of a window that holds little, and the pages of
# one space read by page.
mutate "the two reads of a step see different snapshots" internal/feed/recent.go \
  's.replace("IsoLevel: pgx.RepeatableRead", "IsoLevel: pgx.ReadCommitted")' ./internal/feed/ -run '^TestRecentAnswersFromOneSnapshotWhateverIsPurgedBetweenItsReads$'
mutate "recent asked for no items reads anyway" internal/feed/recent.go \
  's.replace("if a.Limit < 1 {", "if a.Limit < 1 \x26\x26 false {")' ./internal/feed/ -run '^TestRecentAskedForNoItemsGivesNoneWithoutFailing$'
mutate "a window that holds little is widened" internal/feed/recent.go \
  's.replace("if len(items)*widenFactor < a.Limit {", "if false {")' ./internal/feed/ -run '^TestRecentDoesNotWidenAWindowThatHoldsLittleOfWhatTheReaderSees$'
mutate "a window that holds a tenth of a page is not widened" internal/feed/recent.go \
  's.replace("if len(items)*widenFactor < a.Limit {", "if len(items)*widenFactor <= a.Limit {")' ./internal/feed/ -run '^TestRecentDoesNotWidenAWindowThatHoldsLittleOfWhatTheReaderSees$'
mutate "a small space is not read by its pages" internal/feed/recent.go \
  's.replace("\t\tif fits {", "\t\tif fits \x26\x26 false {")' ./internal/feed/ -run '^TestRecentOfASmallSpaceIsReadByItsPagesAtOnce$'
mutate "a space of a window of pages is taken as larger" internal/feed/recent.go \
  's.replace("return pages <= s.window, nil", "return pages < s.window, nil")' ./internal/feed/ -run '^TestRecentOfASmallSpaceIsReadByItsPagesAtOnce$'
mutate "a reader of many pages is read by their pages" internal/feed/recent.go \
  's.replace("return pages <= s.window, nil", "return true, nil")' ./internal/feed/ -run '^TestTheLastStepOfRecentReadsTheVersionsOfTheReadersPagesOnlyWhenTheyAreFew$'
mutate "the last step of a space reads every version" internal/feed/recent.go \
  's.replace("if a.Space != nil {\n\t\treturn pagesChangesSQL, nil\n\t}", "if a.Space != nil {\n\t\treturn changesSQL, nil\n\t}")' ./internal/feed/ -run '^TestTheLastStepOfRecentReadsTheVersionsOfTheReadersPagesOnlyWhenTheyAreFew$'
mutate "the last step of a reader of a few pages reads every version" internal/feed/recent.go \
  's.replace("\tif fits {\n\t\treturn pagesChangesSQL, nil", "\tif fits \x26\x26 false {\n\t\treturn pagesChangesSQL, nil")' ./internal/feed/ -run '^TestTheLastStepOfRecentReadsTheVersionsOfTheReadersPagesOnlyWhenTheyAreFew$'
mutate "the feed of a space shows a version readers do not have" internal/feed/feed.go \
  's.replace("AND NOT i.silent AND i.number <= sp.current_version", "AND NOT i.silent")' ./internal/feed/ -run '^TestTheReadByPagesIsTheWholeFeedWhateverItsLimitAndSpace$'
mutate "the feed of a space shows a silent version" internal/feed/feed.go \
  's.replace("WHERE i.page_id = sp.id AND NOT i.silent AND", "WHERE i.page_id = sp.id AND")' ./internal/feed/ -run '^TestTheReadByPagesIsTheWholeFeedWhateverItsLimitAndSpace$'
mutate "the feed leaves out who made a change" internal/feed/feed.go \
  's.replace("COALESCE((SELECT u.display_name FROM users u WHERE u.id = c.author_id), \x27\x27) AS author", "\x27\x27 AS author")' ./internal/feed/ -run '^TestRecentNamesTheAuthorOfEachItemFromEveryStep$'
mutate "the feed of a space ignores the spaces of the credential" internal/feed/feed.go \
  's.replace("ELSE ARRAY(SELECT s FROM unnest(` + credential + `::uuid[]) s WHERE s = ` + space + `) END)", "ELSE ARRAY[` + space + `]::uuid[] END)")' ./internal/feed/ -run '^TestTheReadByPagesIsTheWholeFeedWhateverItsLimitAndSpace$'
# Spec 121, wave AU11: details, who may change a rule, the take-over with a reason, failure notices, new triggers.
mutate "a manager cannot change a rule its holder opened to managers" internal/automation/service.go \
  's.replace("case r.mayBeChangedByManagers():", "case false \x26\x26 r.mayBeChangedByManagers():")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "any manager changes a rule its holder kept to itself" internal/automation/service.go \
  's.replace("case r.mayBeChangedByManagers():", "case true:")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a change by a manager leaves a rule that is on switched on" internal/automation/service.go \
  's.replace("SET name = $2, enabled = false, definition = $3, trigger = $4, next_run_at = $5,\n\t\t\tupdated_at", "SET name = $2, definition = $3, trigger = $4, next_run_at = $5,\n\t\t\tupdated_at")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a manager switches a rule on" internal/automation/service.go \
  's.replace("r.holderDetailsDiffer(in) || (in.Enabled \x26\x26 !r.Enabled)", "r.holderDetailsDiffer(in)")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a manager lends the rule another account" internal/automation/service.go \
  's.replace("if otherAccount || r.holderDetailsDiffer(in)", "if (otherAccount \x26\x26 false) || r.holderDetailsDiffer(in)")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a manager chooses what a failure tells the owner" internal/automation/details.go \
  's.replace("(in.FailureNotice != nil \x26\x26 *in.FailureNotice != r.FailureNotice)", "false")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a manager chooses who may change the rule" internal/automation/details.go \
  's.replace("(in.WhoMayChange != nil \x26\x26 *in.WhoMayChange != r.WhoMayChange) ||", "false ||")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "someone who may only switch off changes the description" internal/automation/service.go \
  's.replace("otherAccount || !details.none()", "otherAccount || (!details.none() \x26\x26 false)")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$|^TestARuleKeepsItsDetailsAndAnOldClientNeverWipesThem$'
mutate "a change by a manager tells nobody" internal/automation/service.go \
  's.replace("return s.tellHolders(ctx, tx, c, e.before, \"changed_by_other\")", "return nil")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a change by a manager is not marked in the audit" internal/automation/service.go \
  's.replace("audited[\"by_other_than_holder\"] = true", "")' $app -run '^(TestByDefaultOnlyTheOwnerChangesARuleAndItsDetails|TestWhenManagersMayChangeARuleTheirChangeSwitchesItOffAndTellsTheHolder|TestAManagerNeverSwitchesOnOrChoosesWhatOnlyTheHolderChooses|TestAChangeByAManagerAsksTheHolderToTryTheDangerousStepsAgain)$'
mutate "a take-over needs no reason" internal/automation/details.go \
  's.replace("if err != nil || reason == \"\" || holdsUnsafeCharacter(reason, \"\") {", "if err != nil || holdsUnsafeCharacter(reason, \"\") {")' ./internal/automation/ -run '^TestAReasonIsNeededAndShortAndTrimmed$'
mutate "a reason can be any length" internal/pending/pending.go \
  's.replace("|| utf8.RuneCountInString(reason) > MaxReason ||", "||")' ./internal/automation/ -run '^TestAReasonIsNeededAndShortAndTrimmed$'
mutate "the reason of a take-over is not kept" internal/automation/service.go \
  's.replace("\"reason\": reason})", "})")' $app -run '^TestATakeOverNeedsAReasonThatIsKeptOnlyInTheAudit$'
mutate "a take-over does not tell the previous holder" internal/automation/service.go \
  's.replace("return s.tellHolders(ctx, tx, c, previous, \"taken_over\")", "return nil")' $app -run '^TestATakeOverNeedsAReasonThatIsKeptOnlyInTheAudit$'
mutate "a change of labels is not audited" internal/automation/service.go \
  's.replace("if !details.has(\"labels\") {", "if true {")' $app -run '^TestTheLabelsAndChangesOfARuleAreAudited$'
mutate "a rule changes with no field named in the audit" internal/automation/service.go \
  's.replace("return append(changed, details.fields...), nil", "return changed, nil")' $app -run '^TestTheLabelsAndChangesOfARuleAreAudited$'
mutate "a label twice in a rule is kept twice" internal/automation/details.go \
  's.replace("out = slices.Compact(out)", "")' ./internal/automation/ -run '^TestLabelsAreCleanedSortedOnceEachAndTheChangeNamesWhatCameAndWent$'
mutate "a rule may have any number of labels" internal/automation/details.go \
  's.replace("len(out) > maxRuleLabels", "len(out) > maxRuleLabels+1000")' ./internal/automation/ -run '^TestBadDetailsAreRefusedAndLeaveTheRuleAlone$'
mutate "a description may be any length" internal/automation/details.go \
  's.replace("utf8.RuneCountInString(text) > maxDescriptionRunes", "utf8.RuneCountInString(text) > maxDescriptionRunes+1000")' ./internal/automation/ -run '^(TestBadDetailsAreRefusedAndLeaveTheRuleAlone|TestADescriptionOfExactlyTheLongestLengthIsKept)$'
mutate "a detail the request leaves out is wiped" internal/automation/details.go \
  's.replace("if in.Description == nil {\n\t\treturn nil\n\t}", "if in.Description == nil {\n\t\tin.Description = new(string)\n\t}")' ./internal/automation/ -run '^TestADetailTheRequestLeavesOutStaysAsItIs$'
mutate "the list of rules ignores the label filter" internal/automation/rulelist.go \
  's.replace("q.add(`{1}::text = ANY (r.labels)`, label)", "_ = label")' $app -run '^TestTheListOfRulesFiltersByLabel$'
mutate "the guard of dangerous steps waits on bad details" internal/automation/guard.go \
  's.replace("if _, err := r.applyDetails(in); err != nil {\n\t\treturn false, err\n\t}", "")' $app -run '^TestARequestTheSaveWouldRefuseIsNeverKeptForApproval$'
mutate "the owner is told of a failure that they asked not to hear of" internal/automation/run.go \
  's.replace("case NoticeNever:\n\t\treturn false, nil", "case NoticeNever:\n\t\treturn true, nil")' $app -run '^(TestAnOwnerWhoWantsNoFailureNoticesIsToldNothing|TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell|TestEveryFailureIsToldAtMostOnceAnHour)$'
mutate "the owner who asked for the first failure is told of every one" internal/automation/run.go \
  's.replace("case NoticeEvery:", "case NoticeEvery, NoticeFirst:")' $app -run '^(TestAnOwnerWhoWantsNoFailureNoticesIsToldNothing|TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell|TestEveryFailureIsToldAtMostOnceAnHour)$'
mutate "the owner who asked for every failure is told more than once an hour" internal/automation/run.go \
  's.replace("(told_at IS NULL OR told_at <= $3)", "(told_at IS NULL OR told_at <= $3 OR true)")' $app -run '^(TestAnOwnerWhoWantsNoFailureNoticesIsToldNothing|TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell|TestEveryFailureIsToldAtMostOnceAnHour)$'
mutate "a failure after a failure is a first failure" internal/automation/run.go \
  's.replace("return state == \"failed\", err", "return false, err")' $app -run '^(TestAnOwnerWhoWantsNoFailureNoticesIsToldNothing|TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell|TestEveryFailureIsToldAtMostOnceAnHour)$'
mutate "the owner of a rule is told of skipped values on a day when some runs did not skip" internal/automation/skipnotice.go \
  's.replace("AND NOT EXISTS (SELECT 1 FROM automation_runs x WHERE x.rule_id", "AND NOT EXISTS (SELECT 1 FROM automation_runs x WHERE false AND x.rule_id")' $app -run '^(TestTheOwnerIsToldOnceADayOfAStepSkippedForAValueOnEveryRun|TestNothingIsToldOfSkippedValuesWhenOneRunOfTheDayWentWhole|TestNothingIsToldOfSkippedValuesToAnOwnerWhoWantsNoNoticesOrForARuleThatNeverRan)$'
mutate "the owner is told of skipped values again within the day" internal/automation/skipnotice.go \
  's.replace("(skip_told_at IS NULL OR skip_told_at <= $3)", "($3::timestamptz IS NOT NULL)").replace("AND (r.skip_told_at IS NULL OR r.skip_told_at <= $1)", "AND ($1::timestamptz IS NOT NULL)")' $app -run '^(TestTheOwnerIsToldOnceADayOfAStepSkippedForAValueOnEveryRun|TestNothingIsToldOfSkippedValuesWhenOneRunOfTheDayWentWhole|TestNothingIsToldOfSkippedValuesToAnOwnerWhoWantsNoNoticesOrForARuleThatNeverRan)$'
mutate "an owner who wants no failure notices is told of skipped values" internal/automation/skipnotice.go \
  's.replace("r.failure_notice <> $4", "(r.failure_notice <> $4 OR true)")' $app -run '^(TestTheOwnerIsToldOnceADayOfAStepSkippedForAValueOnEveryRun|TestNothingIsToldOfSkippedValuesWhenOneRunOfTheDayWentWhole|TestNothingIsToldOfSkippedValuesToAnOwnerWhoWantsNoNoticesOrForARuleThatNeverRan)$'
mutate "a rule with a new trigger is of format 1" internal/automation/format.go \
  's.replace("format := max(formatOne, triggerFormats[d.Trigger.Kind])", "format := formatOne")' ./internal/automation/ -run '^(TestEveryNewTriggerHasAFormatAboveOne|TestARuleWithANewTriggerIsFormatTwoSoAnOldNodeRunsNothing)$'
mutate "a database made is not told apart from a page" internal/automation/match.go \
  's.replace("return []string{\"database.created\"}", "return nil")' $app -run '^TestADatabaseAndAFolderEachStartTheirOwnRule$'
mutate "a folder made is not told apart from a page" internal/automation/match.go \
  's.replace("return []string{\"folder.created\"}", "return nil")' $app -run '^TestADatabaseAndAFolderEachStartTheirOwnRule$'
mutate "a reopened task does not start a rule" internal/automation/match.go \
  's.replace("\"task.reopened\":      {\"task.reopened\", \"task.changed\"},", "")' ./internal/automation/ -run '^TestEventsSortToTriggers$'
mutate "a file on a blog post is told as a file on a page" internal/automation/match.go \
  's.replace("if kind == \"post\" {", "if false {")' $app -run '^TestFilesAreToldApartByTheKindOfPageTheyAreOn$'
mutate "a change by a manager that lost the race to a close of the rule is written" internal/automation/service.go \
  's.replace("AND account_id = $10 AND who_may_change = $11`", "AND account_id = $10 AND ($11::text IS NOT NULL)`")' $app -run '^TestAChangeByAManagerThatLostARaceWritesNothing$'
mutate "a change by a manager that lost the race to a take-over is written" internal/automation/service.go \
  's.replace("WHERE id = $1 AND owner_id = $9 AND account_id = $10 AND who_may_change = $11`", "WHERE id = $1 AND ($9::uuid IS NOT NULL) AND ($10::uuid IS NOT NULL) AND who_may_change = $11`")' $app -run '^TestAChangeByAManagerThatLostARaceWritesNothing$'
mutate "a change by a manager that lost the race is not told as one" internal/automation/service.go \
  's.replace("if tag.RowsAffected() == 0 {\n\t\t\treturn errMoved()\n\t\t}\n\t\taudited :=", "_ = tag\n\t\taudited :=")' $app -run '^TestAChangeByAManagerThatLostARaceWritesNothing$'
# Wave AU11, after the review: a rule that someone else changed, take-over defaults, plain text, notices.
mutate "a change by a manager leaves no mark" internal/automation/service.go \
  's.replace("labels = $8, changed_by_other_at = now()\n\t\t\tWHERE", "labels = $8\n\t\t\tWHERE")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "a rule that someone else changed is switched on without a look" internal/automation/guard.go \
  's.replace("review := e.was != nil \x26\x26 e.was.ChangedByOtherAt != nil", "review := false")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "the confirmation of a changed rule is not compared with its hash" internal/automation/guard.go \
  's.replace("if e.confirm != so.hash \x26\x26 so.review {", "if false {")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "a changed rule is switched on by an app that no person approved" internal/automation/guard.go \
  's.replace("if so.review \x26\x26 !e.asking \x26\x26 !seenByAPerson(e.caller.Meta.Via) {", "if false {")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "a request of an assistant for a changed rule goes ahead without approval" internal/automation/guard.go \
  's.replace("return so.asks(), err", "return len(so.steps) > 0, err")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "a confirmed switch-on of a changed rule keeps the mark" internal/automation/service.go \
  's.replace("changed_by_other_at = CASE WHEN $3 THEN NULL ELSE changed_by_other_at END", "changed_by_other_at = changed_by_other_at")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "saving a changed rule off clears the mark" internal/automation/service.go \
  's.replace("changed_by_other_at = CASE WHEN $3 THEN NULL ELSE changed_by_other_at END", "changed_by_other_at = NULL")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "the refusal of a changed rule does not name its steps" internal/automation/guard.go \
  's.replace("Fields:  fieldsOf(d.allSteps(), \"changed\"", "Fields:  fieldsOf(nil, \"changed\"")' $app -run '^(TestAHolderSwitchesOnARuleAManagerChangedOnlyByConfirmingItsSteps|TestARuleSavedOffByItsHolderKeepsTheMarkUntilTheStepsAreConfirmed|TestAManagersSecondChangeKeepsTheMarkOfTheFirst|TestAnAssistantSwitchesOnAChangedRuleOnlyWhenItsHolderApproves|TestAnAppConnectedThroughAGrantSwitchesOnAChangedRuleOnlyWithAPersonsApproval)$'
mutate "an approval without its person's name counts" internal/automation/guard.go \
  's.replace("return via.PendingActionID != \"\" \x26\x26 (via.ApprovedBy != \"\" || via.ApprovedInSession != \"\")", "return via.PendingActionID != \"\"")' ./internal/automation/ -run '^TestAChangedRuleIsSwitchedOnByAPersonOrWithAPersonsApproval$'
mutate "a take-over keeps the choices of the previous holder" internal/automation/service.go \
  's.replace("r.WhoMayChange, r.FailureNotice = ChangeOwnerOnly, NoticeFirst\n", "")' $app -run '^TestATakeOverGivesTheNewHolderTheDefaultsOfWhatOnlyTheHolderChooses$'
mutate "a reason with a control character or a mark that turns text round is kept" internal/automation/details.go \
  's.replace("|| holdsUnsafeCharacter(reason, \"\") {", "{")' $app -run '^TestATakeOverReasonIsOneLineOfPlainText$'
mutate "a description with a control character is kept" internal/automation/details.go \
  's.replace("if holdsUnsafeCharacter(text, \"\\n\\r\\t\") {", "if false {")' $app -run '^TestADescriptionHoldsNoControlCharacterButMayHaveLines$'
mutate "text that turns the direction of reading is not refused" internal/automation/details.go \
  's.replace("if !utf8.ValidString(text) || plaintext.WithoutDirectionMarks(text) != text {", "if !utf8.ValidString(text) || plaintext.WithoutDirectionMarks(text) != text \x26\x26 false {")' $app -run '^(TestATakeOverReasonIsOneLineOfPlainText|TestADescriptionHoldsNoControlCharacterButMayHaveLines)$'
mutate "a failure after a run that went well waits for the hour" internal/automation/run.go \
  's.replace("\tfailedBefore, err := s.failedBefore(ctx, tx, r)\n\treturn !failedBefore, err", "\tfailedBefore, err := s.failedBefore(ctx, tx, r)\n\tif err != nil || failedBefore {\n\t\treturn false, err\n\t}\n\ttag, err := tx.Exec(ctx, `UPDATE automation_rules SET told_at = $2 WHERE id = $1 AND (told_at IS NULL OR told_at <= $3)`,\n\t\tr.rule.ID, s.now(), s.now().Add(-failureNoticeSpacer))\n\treturn tag.RowsAffected() == 1, err")' $app -run '^TestAFailureAfterARecoveryIsToldAtOnceWhateverTheHourSaysForEvery$'
mutate "a failure that was told before is told again for first" internal/automation/run.go \
  's.replace("\treturn !failedBefore, err", "\t_ = failedBefore\n\treturn true, err")' $app -run '^(TestTheFirstFailureIsToldOnlyOnceAndAgainAfterARunThatWentWell)$'
mutate "a rule that cannot be told stops the pass of skipped values" internal/automation/skipnotice.go \
  's.replace("failed = append(failed, fmt.Errorf(\"rule %s: %w\", id, err))", "_ = fmt.Errorf(\"rule %s: %w\", id, err)\n\t\t\treturn err")' $app -run '^TestARuleThatCannotBeToldOfSkippedValuesDoesNotStopTheOthers$'
mutate "the pass of skipped values hides the rule it could not tell" internal/automation/skipnotice.go \
  's.replace("return errors.Join(failed...)", "_ = errors.Join(failed...)\n\treturn nil")' $app -run '^TestARuleThatCannotBeToldOfSkippedValuesDoesNotStopTheOthers$'
mutate "the holder of an instance rule is told nothing" internal/automation/run.go \
  's.replace("\treturn s.Notify.Deliver(ctx, tx, row)\n}\n\n// pageOfNotice", "\tif row.PageID == uuid.Nil {\n\t\treturn nil\n\t}\n\treturn s.Notify.Deliver(ctx, tx, row)\n}\n\n// pageOfNotice")' $app -run '^TestTheHolderOfAnInstanceRuleIsToldWithoutAPageToHangTheNoticeOn$'
mutate "a notice without a page is not in the list" internal/notify/list.go \
  's.replace("AND (n.page_id IS NULL OR v.page_id IS NOT NULL)", "AND v.page_id IS NOT NULL")' $app -run '^TestTheHolderOfAnInstanceRuleIsToldWithoutAPageToHangTheNoticeOn$'
mutate "a notice without a page is not counted on the bell" internal/notify/list.go \
  's.replace("WHERE r.page_id IS NULL\n\t\t   OR r.page_id IN", "WHERE r.page_id IN")' $app -run '^TestTheHolderOfAnInstanceRuleIsToldWithoutAPageToHangTheNoticeOn$'
mutate "notices without a page are put on one line" internal/notify/notify.go \
  's.replace("if r.Type == TypeInvitationAnswer || r.PageID == uuid.Nil {", "if r.Type == TypeInvitationAnswer {")' $app -run '^TestTheHolderOfAnInstanceRuleIsToldWithoutAPageToHangTheNoticeOn$'
# Wave AU11, the frontend: the details of a rule.
mutate_web "the labels of a rule are kept twice" src/views/rule-chain/rule-details.ts \
  's.replace("return [...new Set(cleaned)].sort();", "return cleaned.sort();")' src/views/rule-chain/rule-details.test.ts
mutate_web "someone who does not hold a rule sends what only its holder chooses" src/views/rule-chain/rule-details.ts \
  's.replace("if (saved \x26\x26 !saved.you_hold) return body;", "")' src/views/rule-chain/rule-details.test.ts
mutate_web "a rule that was not changed is marked as changed" src/views/rule-chain/rule-details.ts \
  's.replace("a.description.trim() === b.description.trim()", "a.description === b.description")' src/views/rule-chain/rule-details.test.ts
mutate_web "the former triggers are offered again" src/views/rule-definition.ts \
  's.replace("EVENT_TRIGGERS.filter((kind) => !FORMER_TRIGGERS.includes(kind))", "EVENT_TRIGGERS")' src/views/rule-chain/rule-details.test.ts
mutate_web "a rule that someone else changed is switched on from the list at once" src/views/automation/automation-model.ts \
  's.replace("rule.changed_by_other_at !== null;\n  return !switchState", "false;\n  return !switchState")' src/views/automation/automation-model.test.ts
mutate_web "a notice about a rule without a page points at a page" src/components/notifications.tsx \
  's.replace("if (n.type === \x27rule\x27 \x26\x26 !n.address \x26\x26 n.data.rule_id) return", "if (false) return")' src/components/together.test.ts
mutate_web "the steps a holder confirms leave out the steps of an arm" src/views/switch-on.tsx \
  's.replace("...(action.steps ?? []).map(", "...[].map(")' src/views/switch-on.test.ts

# Wave FX19: the leases of periodic tasks, jobs a stopped worker left, and jobs whose work is gone.
jobs=./internal/jobs/
mutate "a lease is not renewed while its task works" internal/jobs/periodic.go \
  's.replace("return s.renew(ctx, t.Name, held) }})", "return !held.IsZero(), nil }})")' $jobs -run '^TestALeaseIsRenewedWhileItsTaskWorks$'
mutate "a late holder frees the lease of its successor" internal/jobs/periodic.go \
  's.replace("SET lease_until = \x27epoch\x27 WHERE name = $1 AND last_run = $2\", name, held)", "SET lease_until = \x27epoch\x27 WHERE name = $1 AND $2::timestamptz IS NOT NULL\", name, held)")' $jobs -run '^TestALateHolderLeavesTheLeaseOfItsSuccessor$'
mutate "a holder that lost its lease runs on" internal/jobs/periodic.go \
  's.replace("took it over; stopping\", r.attrs...)\n", "took it over; stopping\", r.attrs...)\n\t\treturn true\n")' $jobs -run '^(TestAHolderThatLostItsLeaseStopsItsTask|TestAJobFailedAsLeftBehindStopsAndKeepsThatEnd)$'
mutate "the lease of a periodic task lasts half an hour" internal/jobs/periodic.go \
  's.replace("var taskLease = leaseTiming{length: 2 * time.Minute,", "var taskLease = leaseTiming{length: 30 * time.Minute,")' $jobs -run '^TestTheLeaseOfAPeriodicTaskIsShortAndRenewedOften$'
mutate "a lease outlives a stopped holder" internal/jobs/periodic.go \
  's.replace("SET lease_until = now() + make_interval(secs => $2), last_run = now()", "SET lease_until = now() + make_interval(secs => $2 * 3600), last_run = now()")' $jobs -run '^TestALeaseOfAHolderThatStoppedIsTakenOverWithinItsLength$'
mutate "a job keeps no heartbeat" internal/jobs/jobs.go \
  's.replace("\"UPDATE jobs SET heartbeat_at = now() WHERE id = $1 AND \"+heldBy", "\"UPDATE jobs SET heartbeat_at = heartbeat_at WHERE id = $1 AND \"+heldBy")' $jobs -run '^TestARunningJobShowsItsWorkerIsAlive$'
mutate "a job of a stopped worker waits for the old bound" internal/jobs/jobs.go \
  's.replace("(heartbeat_at >= started_at AND heartbeat_at < now() - make_interval(secs => @beat))", "(heartbeat_at >= started_at AND @beat::float8 < 0)")' $jobs -run '^TestAJobWhoseWorkerStoppedIsFailedWithinMinutes$'
mutate "a job of an older release is failed early" internal/jobs/jobs.go \
  's.replace("(heartbeat_at >= started_at AND heartbeat_at", "(heartbeat_at IS NOT NULL AND heartbeat_at")' $jobs -run '^TestAJobWhoseWorkerStoppedIsFailedWithinMinutes$'
mutate "the kind of a left job is not told" internal/jobs/jobs.go \
  's.replace("hook, ok := s.interrupted[j.Kind]\n\t\tif !ok {\n\t\t\treturn nil\n\t\t}\n\t\treturn hook(ctx, tx, j)", "hook, ok := s.interrupted[\"\"]\n\t\tif !ok {\n\t\t\treturn nil\n\t\t}\n\t\treturn hook(ctx, tx, j)")' $jobs -run '^TestTheKindOfAJobAStoppedWorkerLeftSettlesIt$'
mutate "a late end overwrites a settled job" internal/jobs/jobs.go \
  's.replace("finished_at = now() WHERE id = $1 AND status = \x27running\x27 AND started_at = $4\"", "finished_at = now() WHERE id = $1 AND $4::timestamptz IS NOT NULL\"")' $jobs -run '^TestAJobFailedAsLeftBehindStopsAndKeepsThatEnd$'
mutate "a cancelled job counts as failed" internal/jobs/jobs.go \
  's.replace("\tcase errors.Is(runErr, ErrCancelled):\n", "\tcase errors.Is(runErr, ErrCancelled) \x26\x26 false:\n")' $app -run '^TestTheQueuedJobOfARuleThatWasDeletedEndsAsCancelled$'
mutate "a run a stopped worker left stays running" internal/automation/service.go \
  's.replace("\td.Jobs.OnInterrupted(JobRun, s.runInterrupted)\n", "")' $app -run '^(TestARunAStoppedWorkerLeftRunsOnceMore|TestARunLeftTwiceEndsFailedAsInterrupted)$'
mutate "a left run is tried again without end" internal/automation/run.go \
  's.replace("\tif !in.Retried {\n", "\tif true {\n")' $app -run '^TestARunLeftTwiceEndsFailedAsInterrupted$'
mutate "a job whose run is gone fails" internal/automation/run.go \
  's.replace("return nil, \"\", fmt.Errorf(\"automation: run %s: %w\", id, jobs.ErrCancelled)", "return nil, \"\", err")' $app -run '^TestTheQueuedJobOfARuleThatWasDeletedEndsAsCancelled$'
# Wave FX19: webhook delivery keeps pace, shares between endpoints, and measures its lag.
mutate "webhooks are sent one at a time" internal/webhooks/delivery.go \
  's.replace("sending := make(chan struct{}, tn.share)", "sending := make(chan struct{}, 1)")' $app -run '^TestDeliveryKeepsPaceWithFourTimesTheModelOnOneEndpoint$'
mutate "a run of webhooks has no time budget" internal/webhooks/delivery.go \
  's.replace("r := s.newDeliveryRun(time.Now().Add(s.timing.budget))", "r := s.newDeliveryRun(time.Now().Add(time.Hour))")' $app -run '^TestAnEndpointWithABacklogDoesNotHoldUpAnother$'
mutate "an endpoint that cannot be sent to is tried again in the same run" internal/webhooks/delivery.go \
  's.replace("if err != nil || off {\n\t\t\t\tr.aside.add(t.ID, err)\n", "if err != nil || off {\n")' $app -run '^TestADeliveryThatCannotBeSentDoesNotStopTheOthers$'
mutate "an endpoint is switched off more than once" internal/webhooks/webhooks.go \
  's.replace("SET enabled = false WHERE id = $1 AND enabled\"", "SET enabled = false WHERE id = $1\"")' $app -run '^TestFailuresSideBySideSwitchAnEndpointOffOnce$'
mutate "the lag of webhooks counts planned retries" internal/webhooks/delivery.go \
  's.replace("WHERE e.enabled AND d.state = \x27waiting\x27 AND d.next_attempt <= now()`", "WHERE e.enabled AND d.state = \x27waiting\x27`")' $app -run '^TestTheLagOfWebhooksMeasuresDelivery$'
# Wave FX19: readiness means "can serve"; busy is a note.
mutate "readiness waits behind a full pool" internal/app/app.go \
  's.replace("if err := a.probe.Ping(ctx); err != nil {", "if err := a.pool.Ping(ctx); err != nil {")' $app -run '^TestAFullPoolStaysReadyAndChecksTheDatabaseOnItsOwn$'
mutate "busy is not noted" internal/httpapi/server.go \
  's.replace("notes = append(notes, \"busy\")", "_ = notes")' $app -run '^TestReadyzSaysBusyAsANoteWhileItAnswersReady$'
# Wave FX19: the backup packs the stored files itself, without temporaries, and fails on a file it cannot read.
mutate "temporary files of the store are packed" internal/worker/pack.go \
  's.replace("if startsWithAny(name, storeTemporaryPrefixes) {", "if false {")' $worker -run '^TestThePackedFilesHoldTheStoredFilesWithoutKeysQueueOrTemporaries$'
mutate "the keys and the queue are packed" internal/worker/pack.go \
  's.replace("if slices.Contains(p.excluded, rel) {", "if false {")' $worker -run '^TestThePackedFilesHoldTheStoredFilesWithoutKeysQueueOrTemporaries$'
mutate "a file removed while packing fails the backup" internal/worker/pack.go \
  's.replace("if !errors.Is(err, fs.ErrNotExist) || rel == \".\" {", "if true {")' $worker -run '^TestAFileRemovedWhileThePackReadsIsLeftOutAndNoted$'
mutate "a file that cannot be read is left out" internal/worker/pack.go \
  's.replace("\t\treturn p.unless(rel, err)\n\t}\n\tdefer", "\t\treturn nil\n\t}\n\tdefer")' $worker -run '^TestAFileThatCannotBeReadFailsThePack$'
mutate "a removed file goes before a backup that dumped it has packed it" internal/attachments/attachments.go \
  's.replace("WHERE queued_at < now() - make_interval(secs => $1) ORDER BY queued_at", "WHERE $1::float8 > 0 ORDER BY queued_at")' $app -run '^TestDeleteRestoreAndPurge$'
# Wave FX19: PostgreSQL finishes its shutdown checkpoint.
mutate "Compose kills PostgreSQL in its shutdown checkpoint" compose.yaml \
  's.replace("    stop_grace_period: 5m\n", "")' $app -run '^TestComposeLetsPostgreSQLFinishItsShutdownCheckpoint$'
# Wave FX19: renewals in time and over a pool of their own, jobs cut short, steps not done twice.
mutate "a holder goes on as the next renewal could end with its lease" internal/jobs/periodic.go \
  's.replace("return sinceConfirmed+l.renewEvery+l.renewTimeout() >= l.length", "return sinceConfirmed+l.renewEvery+l.renewTimeout() > l.length")' $jobs -run '^TestAHolderStopsExactlyWhenTheNextRenewalCouldEndPastTheLease$'
mutate "a holder whose claim took long waits a full interval to renew" internal/jobs/periodic.go \
  's.replace("if r.timing.tooLate(time.Since(confirmed)) \x26\x26 !s.renewOrStop(ctx, lost, r, \x26confirmed) {", "if false {")' $jobs -run '^TestAHolderWhoseClaimTookLongRenewsAtOnce$'
mutate "a renewal may take as long as the lease" internal/jobs/periodic.go \
  's.replace("func (l leaseTiming) renewTimeout() time.Duration { return l.renewEvery / 3 }", "func (l leaseTiming) renewTimeout() time.Duration { return l.length }")' $jobs -run '^TestARenewalThatHangsIsGivenUpLongBeforeTheNextIsDue$'
mutate "a holder stops only once its lease lapsed" internal/jobs/periodic.go \
  's.replace("return sinceConfirmed+l.renewEvery+l.renewTimeout() >= l.length", "return sinceConfirmed >= l.length")' $jobs -run '^TestAHolderStopsBeforeItsLeaseCanLapse$'
mutate "a renewal waits behind the pool of work" internal/jobs/periodic.go \
  's.replace("tag, err := s.renewals.Exec(ctx, \"UPDATE job_leases", "tag, err := s.pool.Exec(ctx, \"UPDATE job_leases")' $jobs -run '^TestALeaseIsRenewedWhileThePoolOfWorkIsFull$'
mutate "a job its own worker cut short stays running" internal/jobs/jobs.go \
  's.replace("if errors.Is(runErr, errCutShort) \x26\x26 !errors.Is(runErr, ErrCancelled) {", "if false {")' $jobs -run '^(TestAJobStoppedWithItsWorkerIsSettledByItsKind|TestAJobPastItsTimeLimitIsSettledByItsKind)$'
mutate "a long left job its kind could not settle is asked again at once" internal/jobs/jobs.go \
  's.replace("AND NOT (coalesce(result ? \x27settle_tries\x27, false) AND", "AND NOT (false AND")' $jobs -run '^TestALeftJobItsKindCouldNotSettleWaitsBeforeTheNextTry$'
mutate "a job that failed leaves what it was for unfinished" internal/jobs/jobs.go \
  's.replace("|| tag.RowsAffected() == 0 || status != StatusFailed {", "|| tag.RowsAffected() == 0 || true {")' $jobs -run '^TestAJobThatFailsByItselfIsSettledByItsKind$'
mutate "a kind that cannot settle a left job is asked without end" internal/jobs/jobs.go \
  's.replace("const settleTries = 3", "const settleTries = 1000")' $jobs -run '^TestALeftJobItsKindCannotSettleIsFailedAfterAFewRounds$'
mutate "a step that cannot be done twice is not logged before it is done" internal/automation/run.go \
  's.replace("\treturn secondResults[action]\n", "\treturn false\n")' $app -run '^(TestAStepThatCannotBeDoneTwiceIsLoggedBeforeItIsDone|TestARetriedRunDoesNotRepeatAStepThatWasUnderWay)$'
mutate "a step that was under way is done again" internal/automation/run.go \
  's.replace("r.steps[i].State = stepInterrupted\n\t\t\treturn true", "r.steps[i].State = stepInterrupted\n\t\t\treturn false")' $app -run '^TestARetriedRunDoesNotRepeatAStepThatWasUnderWay$'
mutate "a late job runs a run that ended" internal/automation/run.go \
  's.replace("const runUnderWay = \"state IN (\x27queued\x27, \x27running\x27)\"", "const runUnderWay = \"true\"").replace("func isUnderWay(state string) bool { return state == \"queued\" || state == \"running\" }", "func isUnderWay(string) bool { return true }")' $app -run '^TestARunThatEndedStaysAsItEndedWhenALateJobRunsIt$'
mutate "a step a stop cut off stays under way" internal/automation/run.go \
  's.replace("if saveErr := s.saveOutcome(ctx, r); saveErr != nil {", "if saveErr := s.saveSteps(ctx, r); saveErr != nil {")' $app -run '^TestAStepAGracefulStopCutOffIsDoneWhenTheRunGoesOn$'
mutate "a step of a For each step a stop cut off stays under way" internal/automation/foreach_run.go \
  's.replace("if saveErr := s.saveOutcome(ctx, r); saveErr != nil {", "if saveErr := s.saveSteps(ctx, r); saveErr != nil {")' $app -run '^TestAStepOfAForEachAGracefulStopCutOffIsDoneWhenTheRunGoesOn$'
mutate "a late worker goes on after its run ended" internal/automation/run.go \
  's.replace("\t\treturn errRunEnded\n", "\t\treturn nil\n")' $app -run '^TestALateWorkerStopsOnceItsRunEnded$'
mutate "a chat message counts as one result when done twice" internal/automation/run.go \
  's.replace("\tActChat:           true,\n", "\tActChat:           false,\n")' ./internal/automation/ -run '^TestAChatMessageLeavesASecondResult$'
# Wave FX19: endpoints switch off over time, cut-off deliveries are no failures, turns share the node.
mutate "a short outage of a receiver switches its endpoint off" internal/webhooks/webhooks.go \
  's.replace("if !long || (!gaveUp \x26\x26 failures < failuresToOff) {", "if !gaveUp \x26\x26 failures < failuresToOff {")' $app -run '^TestAShortOutageOfAReceiverLeavesItsEndpointOn$'
mutate "a delivery that used every attempt leaves its endpoint on" internal/webhooks/webhooks.go \
  's.replace("if !long || (!gaveUp \x26\x26 failures < failuresToOff) {", "if !long || failures < failuresToOff {")' $app -run '^TestADeliveryThatUsedEveryAttemptSwitchesItsEndpointOff$'
mutate "a delivery that used every attempt switches off an endpoint that takes others" internal/webhooks/webhooks.go \
  's.replace("if !long || (!gaveUp \x26\x26 failures < failuresToOff) {", "if !gaveUp \x26\x26 (!long || failures < failuresToOff) {")' $app -run '^TestADeliveryThatUsedEveryAttemptLeavesAnEndpointThatTakesOthersOn$'
mutate "a delivery its run cut off counts against the receiver" internal/webhooks/webhooks.go \
  's.replace("\tif ctx.Err() != nil {\n\t\treturn false, fmt.Errorf(\"webhooks: delivery %s cut off", "\tif false {\n\t\treturn false, fmt.Errorf(\"webhooks: delivery %s cut off")' $app -run '^TestADeliveryCutOffByItsRunIsNoFailureOfTheReceiver$'
mutate "an answer at the end of a run is not stored" internal/webhooks/webhooks.go \
  's.replace("ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)\n\tdefer cancel()\n\treturn pgx.BeginFunc", "ctx, cancel := context.WithTimeout(ctx, storeTimeout)\n\tdefer cancel()\n\treturn pgx.BeginFunc")' $app -run '^TestADeliveryTakenJustBeforeItsRunEndsIsStoredAsDelivered$'
mutate "the endpoints take their turns one by one" internal/webhooks/delivery.go \
  's.replace("r.running < r.atOnce", "r.running < 1")' $app -run '^TestEndpointsThatHangDoNotStarveAnother$'
mutate "endpoints that had turns go first again" internal/webhooks/delivery.go \
  's.replace("return fewestTurnsFirst(free, r.taken)[0], share, nil", "return free[0], share, nil")' $app -run '^TestEndpointsThatHangTakeTurnsWithAnotherThatWaits$'
mutate "every endpoint with a delivery due sends at once" internal/webhooks/delivery.go \
  's.replace("slots: make(chan struct{}, atOnce)", "slots: make(chan struct{}, 1000)").replace("r.running < r.atOnce", "r.running < 1000")' $app -run '^TestDeliveryStaysWithinItsShareOfThePool$'
mutate "the turns wait for the slowest of them" internal/webhooks/delivery.go \
  's.replace("\t\tr.finish(<-r.done)\n", "\t\tfor r.running > 0 {\n\t\t\tr.finish(<-r.done)\n\t\t}\n").replace("if !s.deliverBatch(ctx, endpoint, tn, r) {", "if !s.deliverBatch(ctx, endpoint, tn, r) || true {")' $app -run '^TestAHealthyEndpointKeepsItsPaceBesideOneThatHangs$'
# Wave FX19: the packer follows a linked data folder and fails on a stored file that vanished.
mutate "a stored file that vanished is left out" internal/worker/pack.go \
  's.replace("if strings.HasPrefix(rel, storedFiles) \x26\x26 !startsWithAny(rel, removedAtOnce) {", "if false {")' $worker -run '^TestAStoredFileThatVanishesUnexplainedFailsThePack$'
mutate "a file removed at once fails the backup when it vanishes" internal/worker/pack.go \
  's.replace("if strings.HasPrefix(rel, storedFiles) \x26\x26 !startsWithAny(rel, removedAtOnce) {", "if strings.HasPrefix(rel, storedFiles) {")' $worker -run '^TestAStoredFileRemovedAtOnceMayVanish$'
mutate "a linked data folder is packed as the link" internal/worker/pack.go \
  's.replace("root, err := filepath.EvalSymlinks(p.root)", "root, err := p.root, error(nil)")' $worker -run '^TestADataFolderThatIsALinkIsPackedWhole$'
mutate "a master key in a linked data folder is packed with the files" internal/worker/backup.go \
  's.replace("rel, err := filepath.Rel(resolved(data), filepath.Join(resolved(filepath.Dir(key)), filepath.Base(key)))", "rel, err := filepath.Rel(data, key)")' $worker -run '^TestAMasterKeyInALinkedDataFolderStaysOutOfTheFiles$'
mutate "a file of an upload that rolled back is not queued for removal" internal/attachments/attachments.go \
  's.replace("return Attachment{}, errors.Join(err, storage.QueueRolledBack(ctx, s.pool, []string{in.key}))", "return Attachment{}, err")' $app -run '^(TestAnUploadThatRollsBackQueuesItsFileForRemoval|TestANewVersionThatRollsBackQueuesItsFileForRemoval)$'
mutate "the files of a bundle that rolled back are not queued for removal" internal/exchange/bundlein.go \
  's.replace("storage.QueueRolledBack(ctx, s.pool, in.keys)", "storage.QueueRolledBack(ctx, s.pool, nil)")' $app -run '^TestABundleThatRollsBackQueuesItsFilesForRemoval$'
mutate "the files of a Confluence page that rolled back are not queued for removal" internal/exchange/confluence.go \
  's.replace("storage.QueueRolledBack(ctx, w.s.pool, stored)", "storage.QueueRolledBack(ctx, w.s.pool, nil)")' $app -run '^TestAConfluencePageThatRollsBackQueuesItsFilesForRemoval$'
mutate "an index an earlier build left invalid is kept" internal/db/migrate.go \
  's.replace("index := indexBuiltConcurrently(m.SQL)", "index := \"\"")' $db -run '^TestAnIndexAnEarlierBuildLeftInvalidIsBuiltAgain$'
# Wave PF2c: pools by class of work, job lanes and pacing (spec 122).
mutate "every class of work takes the pool of requests" internal/db/pools.go \
  's.replace("\t\treturn c\n\t}\n\treturn Requests", "\t\treturn Requests + 0*c\n\t}\n\treturn Requests")' $db -run '^TestEachClassOfWorkTakesItsConnectionsFromAPoolOfItsOwn$'
mutate "a background pool of no connections is opened" internal/db/pools.go \
  's.replace("\t\tif size < 1 {\n", "\t\tif size < 0 {\n")' $db -run '^TestAPoolSizeBelowOneIsRefused$'
mutate "a background pool of no connections is configured" internal/config/config.go \
  's.replace("Work:   l.positive(\"DB_POOL_WORK\"", "Work:   l.integer(\"DB_POOL_WORK\"")' $cfgpkg -run '^TestABackgroundPoolBelowOneRefusesTheStart$'
mutate "a slot runs the jobs of every lane" internal/jobs/jobs.go \
  's.replace("\t\tkinds := s.kindsOf(lane)\n", "\t\tkinds, _ := s.kinds(), lane\n")' $jobs -run '^(TestEachLaneRunsAtMostItsSlotsAndNoOtherKind|TestARuleRunNeverWaitsForALongOrAShortJob)$'
mutate "the lane of rules has one slot" internal/jobs/jobs.go \
  's.replace("LaneRules: 4,", "LaneRules: 1,")' $jobs -run '^(TestTheLanesOfANodeHoldEightSlots|TestEachLaneRunsAtMostItsSlotsAndNoOtherKind)$'
mutate "the sweeps can take every slot of the long lane" internal/jobs/jobs.go \
  's.replace("LaneLong: 3}", "LaneLong: 2}")' $jobs -run '^TestAReleaseQueuedBehindManySweepsStartsWithinOneBatch$'
mutate "the pool of work has no connection for the third long slot" internal/config/config.go \
  's.replace("DefaultWorkPool   = 11", "DefaultWorkPool   = 10")' $cfgpkg -run '^TestTheBackgroundPoolsHaveTheSizesOfSpec122$'
mutate "a run of a rule waits in the lane of short jobs" internal/jobs/jobs.go \
  's.replace("s.registerIn(LaneRules, kind, h)", "s.registerIn(LaneShort, kind, h)")' $jobs -run '^TestARuleRunNeverWaitsForALongOrAShortJob$'
mutate "background work waits while nobody waits" internal/pacing/pacing.go \
  's.replace("\tif !p.peopleWait() {\n\t\treturn nil\n\t}\n\tstarted", "\tstarted")' ./internal/pacing/ -run '^TestBackgroundWorkGoesOnAtOnceWhileNobodyWaits$'
mutate "background work waits on after people stopped waiting" internal/pacing/pacing.go \
  's.replace("\t\tif !p.peopleWait() {\n\t\t\treturn nil\n\t\t}\n", "")' ./internal/pacing/ -run '^TestBackgroundWorkWaitsWhilePeopleWaitAndGoesOnWhenTheyStop$'
mutate "a yield ignores the end of its context" internal/pacing/pacing.go \
  's.replace("\t\tcase <-ctx.Done():\n\t\t\treturn ctx.Err()\n", "")' ./internal/pacing/ -run '^TestAYieldEndsWithItsContext$'
mutate "one person at a gate is not seen waiting" internal/httpapi/admission.go \
  's.replace("if g.waiting.Load() > 0 {", "if g.waiting.Load() > 1 {")' $httpapi -run '^TestPeopleWaitWhileAnyGateHasSomeoneWaiting$'
mutate "a full pool of requests is not seen as people waiting" internal/httpapi/server.go \
  's.replace("return s.admission.peopleWait() || s.poolFull()", "return s.admission.peopleWait()")' $app -run '^TestTheImportsOfANodeYieldToThePeopleOfThatNode$'
mutate "an import of Confluence never gives way" internal/exchange/confluence.go \
  's.replace("\tif err := w.s.pacer.Yield(ctx); err != nil {\n\t\treturn err\n\t}\n", "")' $app -run '^TestAnImportYieldsWhilePeopleWait$'
mutate "the loops that keep order take the pool of requests" internal/app/app.go \
  's.replace("orderCtx := db.WithClass(stopped, db.Order)", "orderCtx := stopped")' $app -run '^TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests$'
mutate "the consumers of events take the pool of requests" internal/app/app.go \
  's.replace("eventsCtx := db.WithClass(stopped, db.Events)", "eventsCtx := stopped")' $app -run '^TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests$'
mutate "jobs and periodic tasks take the pool of requests" internal/app/app.go \
  's.replace("workCtx := db.WithClass(stopped, db.Work)", "workCtx := stopped")' $app -run '^TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests$'
mutate "the notes of TLS take the pool of requests" internal/app/tlsnotes.go \
  's.replace("db.TLSState(ctx, a.pools.For(ctx))", "db.TLSState(ctx, a.pool)")' $app -run '^TestNoBackgroundLoopTakesAConnectionOfThePoolOfRequests$'
mutate "a stopped consumer keeps its leases" internal/events/consumer.go \
  's.replace("context.WithTimeout(context.WithoutCancel(ctx), releaseWait)", "context.WithTimeout(ctx, releaseWait)")' $ev -run '^TestAStoppedWorkerGivesItsLeasesBack$'
mutate "the relay sets an event aside on a second connection" internal/app/app.go \
  's.replace("return failures.RecordIn(ctx, tx, \"relay\", data, cause)", "return a.failures.Record(ctx, \"relay\", data, cause)")' $app -run '^TestAnEventTooLargeForTheQueueIsSetAsideInAPoolOfOrderOfOneConnection$'
mutate "a copy marks its files on the pool of the copy" internal/attachments/attachments.go \
  's.replace("_, err := s.copyMarks.Exec(ctx,", "_, err := s.pool.Exec(ctx,")' $app -run '^TestACopyWithAFileEndsInAPoolOfWorkOfOneConnection$'
mutate "the marks of copies keep the pool of the service" internal/app/app.go \
  's.replace("\ta.attach.MarkCopiesOver(a.fileCopies)\n", "\n")' $app -run '^TestACopyWithAFileEndsInAPoolOfWorkOfOneConnection$'
mutate "a set in the background takes no turn" internal/templates/sets.go \
  's.replace("if p.background {\n\t\t\tif err := takeTurnIn(", "if false {\n\t\t\tif err := takeTurnIn(")' $app -run '^TestBackgroundSetsTakeTurnsPerPersonAndPerSpace$'
mutate "the turn of a person outlives the set" internal/templates/setjob.go \
  's.replace("pg_try_advisory_xact_lock(hashtextextended(\x27template-set-person:", "pg_try_advisory_lock(hashtextextended(\x27template-set-person:")' $app -run '^TestBackgroundSetsTakeTurnsPerPersonAndPerSpace$'
mutate "the heartbeat of a node takes the pool of work" internal/app/ops.go \
  's.replace("a.renewals.Exec(register, `INSERT INTO nodes", "a.pools.Exec(register, `INSERT INTO nodes")' $app -run '^TestANodeWhoseWorkFillsItsPoolsIsStillSeen$'
mutate "the watch for a restore takes the pool of work" internal/app/restoring.go \
  's.replace("restore.Seen(seen, a.renewals, a.nodeID", "restore.Seen(seen, a.pools, a.nodeID")' $app -run '^TestANodeWhoseWorkFillsItsPoolsIsStillSeen$'
mutate "the look for a restore takes the pool of work" internal/app/restoring.go \
  's.replace("return restore.MustWait(look, a.renewals)", "return restore.MustWait(look, a.pools)")' $app -run '^TestTheLookForARestoreGetsThroughAFullPoolOfWork$'
mutate "the calls of liveness wait without a limit" internal/app/restoring.go \
  's.replace("const livenessTimeout = 4 * time.Second", "const livenessTimeout = time.Hour")' $app -run '^TestStuckCallsOfLivenessLeaveTheHeartbeatsOfJobsAConnection$'
mutate "the heartbeat of a node waits without a limit" internal/app/ops.go \
  's.replace("register, cancel := context.WithTimeout(ctx, livenessTimeout)", "register, cancel := context.WithCancel(ctx)")' $app -run '^TestEachCallOfLivenessEndsWithinItsLimit$'
mutate "the note of serving waits without a limit" internal/app/restoring.go \
  's.replace("seen, cancel := context.WithTimeout(ctx, livenessTimeout)", "seen, cancel := context.WithCancel(ctx)")' $app -run '^TestEachCallOfLivenessEndsWithinItsLimit$'
mutate "the look for a restore waits without a limit" internal/app/restoring.go \
  's.replace("look, cancel := context.WithTimeout(ctx, livenessTimeout)", "look, cancel := context.WithCancel(ctx)")' $app -run '^TestEachCallOfLivenessEndsWithinItsLimit$'
mutate "a worker migrates on the pool of requests" internal/app/app.go \
  's.replace("return work(a.pools.For(ctx))", "return work(a.pool)")' $app -run '^TestContractMigrationsOfAWorkerTakeThePoolOfWork$'
mutate "deliveries at once ignore the pool of work" internal/webhooks/delivery.go \
  's.replace("work := db.MaxConns(db.WithClass(context.Background(), db.Work), s.pool) / 2", "work := db.MaxConns(context.Background(), s.pool) / 2")' ./internal/webhooks/ -run '^TestDeliveriesAtOnceFollowThePoolOfWork$'
mutate "a copy of a branch waits in the lane of short jobs" internal/pages/pages.go \
  's.replace("jb.RegisterLong(jobCopy, s.runCopyJob)", "jb.Register(jobCopy, s.runCopyJob)")' $app -run '^TestACopyOfABranchDoesNotWaitForTheSlotOfShortJobs$'

mutate "a generation lower than the memo's keeps the spaces of the higher one" internal/permissions/spacememo.go \
  's.replace("\tif gen != m.gen {\n\t\tm.gen = gen\n\t\tm.empty()\n\t}\n", "\tif gen > m.gen {\n\t\tm.gen = gen\n\t\tm.empty()\n\t}\n")' $perms -run '^TestAGenerationThatDiffersEmptiesTheMemoWhicheverWayItMoved$'
mutate "a newer generation keeps the spaces of the older one" internal/permissions/spacememo.go \
  's.replace("\t\tm.gen = gen\n\t\tm.empty()\n", "\t\tm.gen = gen\n")' $perms -run '^TestAGenerationThatDiffersEmptiesTheMemoWhicheverWayItMoved$'
mutate "the spaces kept for a person never grow old" internal/permissions/spacememo.go \
  's.replace("m.now().Sub(e.at) >= FactMaxAge", "false")' $perms -run '^TestAKeptSetOutlivesNeitherItsAgeNorTheLimit$'
mutate "the memo of spaces has no limit on its sets" internal/permissions/spacememo.go \
  's.replace("len(m.entries) >= spaceMemoEntryLimit || m.ids", "m.ids")' $perms -run '^TestAKeptSetOutlivesNeitherItsAgeNorTheLimit$'
mutate "the memo of spaces has no limit on its ids" internal/permissions/spacememo.go \
  's.replace(" || m.ids+size > spaceMemoIDLimit }", " }")' $perms -run '^TestTheMemoIsBoundedByTheIdsItHoldsNotOnlyByItsSets$'
mutate "a set too big to keep is stored" internal/permissions/spacememo.go \
  's.replace("\tif !fits {\n\t\treturn\n\t}\n", "")' $perms -run '^TestASetOverTheLimitOfOneSetIsNotKept$'
mutate "an older set stays when a newer one is too big to keep" internal/permissions/spacememo.go \
  's.replace("\tm.forget(key)\n", "")' $perms -run '^TestASetOverTheLimitOfOneSetIsNotKept$'
mutate "sets that expired stay in the memo" internal/permissions/spacememo.go \
  's.replace("\tif at.Sub(m.swept) >= FactMaxAge || full() {\n\t\tm.dropExpired(at)\n\t}\n", "")' $perms -run '^TestExpiredSetsAreDroppedWhenSomethingIsKept$'
mutate "no limit and a limit of no space are the same key" internal/permissions/spacememo.go \
  's.replace("\tif limit == nil {\n\t\treturn person.String() + \"|*\"\n\t}\n", "")' $perms -run '^TestNoLimitAndALimitOfNoSpaceAreDifferentKeys$'
mutate "the spaces of a credential limited to some spaces are the person's" internal/permissions/spacememo.go \
  's.replace("return person.String() + \"|\" + strings.Join(names, \",\")", "return person.String() + \"|\" + strings.Join(names[:0], \",\")")' $perms -run '^TestASetOfSpacesIsKeptPerPersonAndPerLimitOfTheCredential$'
mutate "the memo of spaces follows the slice of its caller" internal/permissions/spacememo.go \
  's.replace("ViewableSpaces{Active: slices.Clone(spaces.Active), All: slices.Clone(spaces.All)}, at: at}", "spaces, at: at}")' $perms -run '^TestASetTheCallerChangesAfterKeepingItIsKeptAsItWas$'
mutate "a search counts a page that a stale memory of spaces picked" internal/search/words.go \
  's.replace("perm_visible_pages(@user, @credential) v WHERE v.page_id = ANY(@ids)", "(SELECT id AS page_id FROM pages) v WHERE v.page_id = ANY(@ids)")' $app -run '^TestAMemoryWiderThanTheTruthStillShowsAndCountsOnlyWhatMayBeSeen$'
mutate "a search trusts the spaces it remembered whatever the generation" internal/search/words.go \
  's.replace("n IS DISTINCT FROM @memogen::bigint AS changed", "@memogen::bigint IS NULL AS changed")' $app -run '^(TestASearchStopsAtOnceWhenAGrantIsTakenAwayAfterTheSpacesWereRemembered|TestASearchFollowsAGrantGivenAfterTheSpacesWereRemembered)$'
mutate "a search that ran out of time is not rolled back" internal/search/words.go \
  's.replace("\t\t\treturn errRanOutOfTime\n", "\t\t\treturn nil\n")' $app -run '^TestASearchThatRunsOutOfTimeSaysSo$'
mutate "the box commits the transaction of a search that ran out of time" internal/search/search.go \
  's.replace("if err := tx.Rollback(ctx); err != nil \x26\x26 fnErr == nil", "if err := tx.Commit(ctx); err != nil \x26\x26 fnErr == nil")' $app -run '^TestAQuickSearchThatRunsOutOfTimeStillAnswersWithTheOtherGroups$'
mutate "a file waiting for review is found in the box" internal/attachments/attachments.go \
  's.replace("\n\t  AND a.id NOT IN (SELECT x.attachment_id FROM perm_unpinned_files($1, ARRAY(SELECT DISTINCT page_id FROM picked)) x)", "")' $app -run '^(TestAFileOnlyTheWorkingVersionHoldsStaysWithItsAuthors|TestAFileNameIsFoundTheSameWayInTheBoxAndOnTheFilesScreen)$'
mutate "the rule of files asked of some pages asks of none" internal/db/migrations/0110_unpinned_files_of_pages.sql \
  's.replace("(pages IS NULL OR pin.page_id = ANY (pages))", "(pages IS NULL OR false)")' $app -run '^TestUnpinnedFilesAskedOfSomePagesAnswersAsForEveryPageAndNoMore$'
mutate "the terms are written after another node switched analytics off" internal/analytics/search_terms.go \
  's.replace("len(taken) == 0 || !st.Enabled || deletedSince", "len(taken) == 0 || deletedSince")' $app -run '^TestAFlushDropsTheTermsWhenAnotherNodeSwitchedAnalyticsOff$'
mutate "a search counts its term while analytics were last seen off" internal/analytics/search_terms.go \
  's.replace("\tif !s.counting.Load() {\n\t\treturn\n\t}\n", "")' $app -run '^TestATermSearchedWhileAnalyticsAreOffIsNeverWritten$'
mutate "switching analytics off keeps what was counted before" internal/analytics/search_terms.go \
  's.replace("\tif !enabled {\n\t\ts.forgetPendingTerms()\n\t}\n", "")' $app -run '^TestATermCountedJustBeforeAnalyticsAreSwitchedOffIsNeverWritten$'
mutate "a flush does not tell the searches whether analytics are on" internal/analytics/search_terms.go \
  's.replace("\ts.followSwitch(seen.enabled, seen.deletion)\n", "\t_ = seen\n")' $app -run '^TestAFlushDropsTheTermsWhenAnotherNodeSwitchedAnalyticsOff$'
mutate "a deletion of view data leaves no mark for the other nodes" internal/analytics/search_terms.go \
  's.replace("mark := deletionMark{ID: uuid.NewString()}", "mark := deletionMark{ID: uuid.NewString()[:0]}")' $app -run '^TestATermCountedBeforeAnotherNodeDeletedTheViewDataIsNeverWritten$'
mutate "a node writes the terms it counted before a deletion that another node made" internal/analytics/search_terms.go \
  's.replace("deletedSince := s.counting.Load() \x26\x26 deletion != s.lastDeletion", "deletedSince := false")' $app -run '^TestATermCountedBeforeAnotherNodeDeletedTheViewDataIsNeverWritten$'
mutate "a node never learns which deletion it has seen" internal/analytics/search_terms.go \
  's.replace("\ts.lastDeletion = deletion\n\tif !enabled {", "\tif !enabled {")' $app -run '^TestATermCountedBeforeAnotherNodeDeletedTheViewDataIsNeverWritten$'
mutate "a flush does not take the lock of the terms" internal/analytics/search_terms.go \
  's.replace("\tif err := lockTerms(ctx, tx); err != nil {\n\t\treturn termsSeen{}, err\n\t}\n", "")' $app -run '^TestAFlushAndADeletionMadeOnAnotherNodeNeverLeaveATermFromBeforeTheDeletion$'
mutate "a deletion of view data does not take the lock of the terms" internal/analytics/analytics.go \
  's.replace("\tif err := lockTerms(ctx, tx); err != nil {\n\t\treturn \"\", err\n\t}\n\tfor _, statement", "\tfor _, statement")' $app -run '^TestAFlushAndADeletionMadeOnAnotherNodeNeverLeaveATermFromBeforeTheDeletion$'
mutate "a change of the switch does not wait for a flush that is writing" internal/analytics/analytics.go \
  's.replace("\tif err := lockTerms(ctx, tx); err != nil {\n\t\treturn \"\", err\n\t}\n\tdeletion, err := readDeletionMark", "\tdeletion, err := readDeletionMark")' $app -run '^TestASwitchMadeOnAnotherNodeWaitsForAFlushThatIsWriting$'
mutate "a deletion of all view data keeps the terms in memory" internal/analytics/search_terms.go \
  's.replace("func (s *Service) forgetPendingTerms() { s.terms.take() }", "func (s *Service) forgetPendingTerms() {}")' $app -run '^TestDeletingViewDataAlsoForgetsTheTermsNotYetWritten$'
mutate "the daily closing leaves the terms in memory unwritten" internal/analytics/analytics.go \
  's.replace("\tif err := s.FlushSearchTerms(ctx); err != nil {\n\t\treturn err\n\t}\n\tst, err := s.Settings(ctx)", "\tst, err := s.Settings(ctx)")' $app -run '^TestClosingTheDaysWritesTheTermsInMemoryFirst$'
mutate "the list of terms leaves the terms in memory out" internal/analytics/reports.go \
  's.replace("\tif err := s.FlushSearchTerms(ctx); err != nil {\n\t\treturn nil, err\n\t}\n", "")' $app -run '^TestTheTermListShowsWhatWasCountedInTheLastMinute$'
mutate "a flood of different terms grows the memory" internal/analytics/search_terms.go \
  's.replace("if !known \x26\x26 len(p.counts) >= maxPendingTerms {\n\t\treturn\n\t}", "_ = known")' ./internal/analytics/ -run '^TestAFloodOfDifferentTermsCannotGrowTheMemoryButKnownTermsStillCount$'
mutate "a term that is not valid text is counted" internal/analytics/search_terms.go \
  's.replace("if !utf8.ValidString(text) {\n\t\treturn\n\t}", "")' ./internal/analytics/ -run '^TestATermThatCannotBeCountedIsLeftOut$'
mutate "a tool of a message takes no place of its own class" internal/httpapi/server.go \
  's.replace("s.admission.innerMiddleware, withQueryLimit", "withQueryLimit")' $app -run '^TestSearchesOverMCPCountInTheShareOfSearch$'
mutate "a tool that saves takes a second place for saving" internal/httpapi/admission.go \
  's.replace("if class == classSave || class == classSignIn {", "if false {")' $httpapi -run '^TestAnInnerSaveTakesNoSecondPlaceForSaving$'
mutate "every request of a message reads the mode of assistants again" internal/httpapi/handlers_mcp.go \
  's.replace("\tr = r.WithContext(withAssistantsMode(r.Context(), mode))\n", "")' $app -run '^TestASearchOverMCPAsksTheDatabaseNoMoreThanItsAPICall$'
mutate "a result over /mcp gives other structured content than its text" internal/mcp/results.go \
  's.replace("return encoded{Text: text.String(), Structured: compact}, nil", "return encoded{Text: text.String(), Structured: json.RawMessage(\"{}\")}, nil")' $mcp -run '^TestAResultHoldsTheSameContentAsTextAndAsStructuredContent$'
# Wave AU13: sweeps over a scope, in batches across jobs.
mutate "a job that does not own a sweep goes on with it" internal/automation/sweep_run.go \
  's.replace("if st.Job != job {", "if false {")' $app -run '^TestAJobThatDoesNotOwnARunningSweepDoesNothing$'
mutate "a second sweep of a rule starts beside the first" internal/automation/sweep_run.go \
  's.replace("AND sweep IS NOT NULL AND state IN (\x27queued\x27, \x27running\x27))`, r.rule.ID", "AND false)`, r.rule.ID")' $app -run '^TestOnlyOneSweepOfARuleRunsAtOnce$'
mutate "two nodes count a group at once" internal/jobs/jobs.go \
  's.replace("SELECT pg_advisory_xact_lock(hashtextextended(\x27jobs-group:\x27 || $1, 0))", "SELECT $1::text")' $app -run '^TestAClaimOfAGroupWaitsWhileAnotherNodeCountsTheGroup$'
mutate "a group is never full" internal/jobs/jobs.go \
  's.replace("return running >= g.Max, nil", "return false, nil")' $app -run '^TestAtMostTwoSweepsRunAtOnceAndOtherJobsPassThem$'
mutate "other jobs wait behind a full group" internal/jobs/jobs.go \
  's.replace("skipped = append(skipped, g.Kinds...)\n\t\t\t\t\tcontinue", "return pgx.ErrNoRows")' $app -run '^TestAtMostTwoSweepsRunAtOnceAndOtherJobsPassThem$'
mutate "a space named another way is pushed into the listing" internal/automation/sweep.go \
  's.replace("(reading == asWritten \x26\x26 id.String() != value)", "false")' ./internal/automation/ -run '^TestOnlyExactLeavesOfAllGroupsArePushedIntoTheListing$'
mutate "the leaves of an any group are pushed into the listing" internal/automation/sweep.go \
  's.replace("\tcase CondAll:\n\t\tfor _, item := range c.Items {\n\t\t\tp.add(item, now)", "\tcase CondAll, CondAny:\n\t\tfor _, item := range c.Items {\n\t\t\tp.add(item, now)")' ./internal/automation/ -run '^TestOnlyExactLeavesOfAllGroupsArePushedIntoTheListing$'
mutate "a page step inside a sweep is not dangerous" internal/automation/sweep.go \
  's.replace("return at.inArm \x26\x26 needsPage(at.action.Type) \x26\x26 d.Actions[at.index].Set.isScope()", "return false")' ./internal/automation/ -run '^TestOnlyAPageStepInsideASweepIsDangerousForTheSweep$'
mutate "a sweep goes past its pages" internal/automation/sweep_run.go \
  's.replace("case st.Looked >= limits.Pages:", "case false:")' $app -run '^TestASweepStopsAtItsLimitAndGoesOnNextRun$'
mutate "a sweep starts a page whose steps take it past its actions" internal/automation/sweep_run.go \
  's.replace("case st.Acted+steps > limits.Actions:", "case st.Acted > limits.Actions:")' $app -run '^TestASweepStopsAtItsActionsBeforeAPage$'
mutate "a sweep goes on past its failures in a row" internal/automation/sweep_run.go \
  's.replace("if st.FailedInARow >= s.sweep.Failures {", "if false {")' $app -run '^TestASweepWhoseStepFailsOnPageAfterPageStopsAsFailed$'
mutate "a page that went well does not start the failures in a row again" internal/automation/sweep_run.go \
  's.replace("\tp.st.FailedInARow = 0\n\treturn false, nil", "\treturn false, nil")' $app -run '^TestAPageOnWhichTheStepsWentWellStartsTheFailuresInARowAgain$'
mutate "the conditions of a query scope are taken as answered by the search" internal/automation/sweep.go \
  's.replace("if set.Of == ScopeQuery {\n\t\treturn pushdown{}", "if false {\n\t\treturn pushdown{}")' ./internal/automation/ -run '^TestAQueryScopeLeavesEveryConditionToBeJudgedOnEachPage$'
mutate "a job put back for later rests only the second" internal/jobs/jobs.go \
  's.replace("j.ID, restBeyondASecond(runErr).Seconds(), j.claimedAt)", "j.ID, 0.0, j.claimedAt)")' $app -run '^TestAJobPutBackForLaterRestsAsLongAsItsHandlerAsked$'
mutate "a batch put back rests longer than five minutes" internal/automation/sweep.go \
  's.replace("return min(max(waited, time.Second), sweepMaxRest)", "return max(waited, time.Second)")' ./internal/automation/ -run '^TestABatchPutBackRestsAsLongAsItHasWaitedUpToFiveMinutes$'
mutate "a busy machine fails the sweep" internal/automation/sweep_run.go \
  's.replace("case e.Kind == apperr.KindBusy:\n\t\treturn jobs.ErrNotYet", "case false:\n\t\treturn jobs.ErrNotYet")' ./internal/automation/ -run '^TestABatchThatFindsTheMachineBusyWaitsAndTriesAgain$'
mutate "a batch of a worker that shuts down is not queued again" internal/automation/sweep_run.go \
  's.replace("if ctx.Err() != nil {\n\t\treturn jobs.ErrNotYet", "if false {\n\t\treturn jobs.ErrNotYet")' ./internal/automation/ -run '^TestABatchOfAWorkerThatShutsDownGoesBackToTheQueue$'
mutate "a step stored as failed lets the steps after it run" internal/automation/sweep_run.go \
  's.replace("return state == stepFailed, nil", "return state == stepDone \x26\x26 false, nil")' $app -run '^TestAStepThatFailedBeforeTheWorkerStoppedKeepsTheStepsAfterItFromThePage$'
mutate "a page half done is counted again" internal/automation/sweep_run.go \
  's.replace("st.Looked, st.After = st.Looked+1, \x26page", "st.After = \x26page").replace("\t\tfailed, err := s.sweepPage(", "\t\tst.Looked++\n\t\tfailed, err := s.sweepPage(")' $app -run '^TestAPageThatWasHalfDoneWhenTheWorkerStoppedIsCountedOnce$'
mutate "a sweep that gets further still ends as stopped working" internal/automation/sweep_run.go \
  's.replace("st.Job, st.Lines, st.ResumesInARow = job, []Step{}, 0", "st.Job, st.Lines = job, []Step{}")' $app -run '^TestASweepThatGoesOnAfterEachStopIsNotEndedAsStoppedWorking$'
mutate "a take-over writes the place it read over the run" internal/automation/sweep_run.go \
  's.replace("SET sweep = sweep || jsonb_build_object(\x27job\x27, $2::text,", "SET sweep = jsonb_set(sweep, \x27{lines}\x27, \x27[]\x27) || jsonb_build_object(\x27job\x27, $2::text,")' $app -run '^TestTakingOverASweepKeepsWhatItsLastJobStoredMeanwhile$'
mutate "a run started twice hands its sweep on twice" internal/automation/sweep_run.go \
  's.replace("err != nil || handed {", "err != nil {")' $app -run '^TestARunThatIsStartedTwiceHandsItsSweepOnOnce$'
mutate "one sweep that cannot be read stops every resume" internal/automation/sweep_run.go \
  's.replace("g.id, err))\n\t\t\tcontinue", "g.id, err))\n\t\t\treturn nil, nil, err")' $app -run '^TestOneRunWhoseSweepCannotBeReadDoesNotKeepTheOthersFromGoingOn$'
mutate "a condition that cannot be judged is noted in every batch" internal/automation/sweep_run.go \
  's.replace("unjudged == \"\" || p.st.Noted {", "unjudged == \"\" {")' $app -run '^TestAConditionThatCannotBeJudgedIsNotedOnceInTheRun$'
mutate "a dry run cut off at a limit does not say so" internal/automation/sweep_dry.go \
  's.replace("if st.Stopped != \"\" {", "if false {")' $app -run '^TestADryRunThatStoppedAtTheLimitOfPagesSaysItTriedPartOfTheScope$'
mutate "asking again queues a second dry run" internal/automation/sweep_dry.go \
  's.replace("if err != nil || open != uuid.Nil {", "if err != nil {")' $app -run '^TestAskingAgainForTheDryRunOverTheScopeFollowsTheOneUnderWay$'
mutate "dry runs over a scope have no limit an hour" internal/automation/sweep_dry.go \
  's.replace("if asked >= maxScopeTestsAnHour {", "if asked < 0 {")' $app -run '^TestSomeoneWhoAskedForTwentyDryRunsInAnHourMustWait$'
mutate_web "the fix in one step is offered beside a Find pages step" src/views/rule-chain/chain-sweep.ts \
  's.replace("(card.kind === \x27action\x27 \x26\x26 card.action.type === \x27find_pages\x27)", "false")' src/views/rule-chain/chain-sweep.test.ts
mutate_web "the fix in one step puts the sweep after the steps that stay" src/views/rule-chain/chain-sweep.ts \
  's.replace("[...kept.slice(0, before), ...block, ...kept.slice(before)]", "[...kept, ...block]")' src/views/rule-chain/chain-sweep.test.ts
# Spec 118, wave CS2b: the tasks of the worker. The table holds its own rule, the tiers are judged
# in the module and again by the worker, a code and a seal guard the third tier, and the reads of what
# runs the installation are open to a token with admin:system and to nobody else.
worktask=./internal/worktask/
cmdpkg=./cmd/kenwerk/
mutate "SQL: the application role changes any column of a task" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF (to_jsonb(NEW) - \x27code_entered\x27 - \x27state\x27 - \x27finished_at\x27) <> (to_jsonb(OLD) - \x27code_entered\x27 - \x27state\x27 - \x27finished_at\x27) THEN", "IF false THEN")' $worktask -run '^TestTheRuleHoldsWhenAnOlderReleaseGrantsEverything$'
mutate "SQL: a code is entered while none waits" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("AND OLD.state <> \x27awaiting_code\x27 THEN", "AND false THEN")' $worktask -run '^TestACodeIsEnteredOnlyWhileOneWaits$'
mutate "SQL: a task is cancelled after it runs" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("OLD.state NOT IN (\x27requested\x27, \x27awaiting_code\x27, \x27confirmed\x27) THEN", "OLD.state NOT IN (\x27requested\x27, \x27awaiting_code\x27, \x27confirmed\x27, \x27running\x27) THEN")' $worktask -run '^TestATaskCannotBeCancelledOnceItRuns$'
mutate "SQL: the application role removes a task" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF TG_OP <> \x27UPDATE\x27 THEN", "IF false THEN")' $worktask -run '^TestTheRuleHoldsWhenAnOlderReleaseGrantsEverything$'
mutate "SQL: the application role adds a task that has begun" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF NEW.state <> \x27requested\x27 OR NEW.claimed_by IS NOT NULL", "IF NEW.claimed_by IS NOT NULL")' $worktask -run '^TestTheApplicationRoleMayOnlyAddARequestAndTakeItBack$'
mutate "SQL: a task begins beside an open restore" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF EXISTS (SELECT 1 FROM ops.restores WHERE finished_at IS NULL) THEN", "IF false THEN")' $worktask -run '^TestARestoreAndATaskExcludeEachOther$'
mutate "SQL: a restore begins beside an open task" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF EXISTS (SELECT 1 FROM ops.tasks WHERE state IN (\x27requested\x27, \x27awaiting_code\x27, \x27confirmed\x27, \x27running\x27)) THEN\n        RAISE EXCEPTION \x27ops.restores", "IF false THEN\n        RAISE EXCEPTION \x27ops.restores")' $worktask -run '^TestARestoreAndATaskExcludeEachOther$'
mutate "SQL: the cancel of a task on a single role is never ended" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF TG_OP = \x27UPDATE\x27 AND NEW.state = \x27cancelled\x27 AND NEW.finished_at IS NULL THEN", "IF false THEN")' $app -run '^TestAnyAdministratorCancelsATaskBeforeItRuns$'
mutate "a request of the second tier needs no system administrator" internal/worktask/request.go \
  's.replace("return p.SystemAdministrator \x26\x26 p.FreshLogin\n\tcase TierCode:", "return p.FreshLogin\n\tcase TierCode:")' $worktask -run '^TestARequestWithLessProofThanItsTierNeedsIsForbiddenAndWritesNothing$'
mutate "a request of the second tier needs no fresh login" internal/worktask/request.go \
  's.replace("return p.SystemAdministrator \x26\x26 p.FreshLogin\n\tcase TierCode:", "return p.SystemAdministrator\n\tcase TierCode:")' $worktask -run '^TestARequestWithLessProofThanItsTierNeedsIsForbiddenAndWritesNothing$'
mutate "a request of the third tier needs no second factor" internal/worktask/request.go \
  's.replace("return p.SystemAdministrator \x26\x26 p.FreshLogin \x26\x26 p.SecondFactor", "return p.SystemAdministrator \x26\x26 p.FreshLogin")' $worktask -run '^TestARequestWithLessProofThanItsTierNeedsIsForbiddenAndWritesNothing$'
mutate "a request is taken with no worker running" internal/worktask/request.go \
  's.replace("if w.Live \x26\x26 w.Can(CapabilityOf(kind)) {", "if w.Can(CapabilityOf(kind)) {")' $worktask -run '^TestARequestNoRunningWorkerCanDoIsRefused$'
mutate "a kind may be asked for again at once" internal/worktask/request.go \
  's.replace("if next != nil \x26\x26 next.After(now) {", "if false {")' $worktask -run '^TestAKindWithALimitCannotBeAskedForAgainTooSoon$'
mutate "a task that began can be cancelled" internal/worktask/request.go \
  's.replace("AND state IN ($3, $4, $5)", "AND state IN ($3, $4, $5, \x27running\x27)")' $worktask -run '^TestATaskIsCancelledBeforeItRunsAndNeverAfter$'
mutate "a second code replaces the first before it was checked" internal/worktask/request.go \
  's.replace("AND code_shown_at IS NOT NULL AND code_entered IS NULL RETURNING kind", "AND code_shown_at IS NOT NULL RETURNING kind")' $worktask -run '^TestACodeIsEnteredOnlyForATaskThatWaitsForOne$'
mutate "the requests of a person whose account expired stay" internal/worktask/leaving.go \
  's.replace("[]string{\"user.disabled\", \"user.expired\", \"user.anonymised\"}", "[]string{\"user.disabled\", \"user.anonymised\"}")' $worktask -run '^TestOnlyTheEventsOfAPersonWhoLeftTakeTheirRequestsBack$'
mutate "the requests of a person who was anonymised stay" internal/worktask/leaving.go \
  's.replace("[]string{\"user.disabled\", \"user.expired\", \"user.anonymised\"}", "[]string{\"user.disabled\", \"user.expired\"}")' $worktask -run '^TestOnlyTheEventsOfAPersonWhoLeftTakeTheirRequestsBack$'
mutate "a failed task is mailed again within twelve hours" internal/worktask/mail.go \
  's.replace("mailed := sentAt != nil \x26\x26 now.Sub(*sentAt) < mailFailureAtMost", "mailed := false")' $worktask -run '^TestFailuresOfAKindAreMailedOncePerTwelveHours$'
mutate "a task of the third tier runs without its seal" internal/worktask/worker.go \
  's.replace("if tier == TierCode \x26\x26 !w.sealHolds(t, params) {", "if false {")' $worktask -run '^TestATaskOfTheThirdTierWithoutASealIsNeverRun$'
mutate "a seal is not checked again at a step" internal/worktask/running.go \
  's.replace("if r.tier == TierCode {", "if false {")' $worktask -run '^(TestATaskWhoseParamsChangeAfterConfirmationStopsAtItsNextStep|TestASealHoldsThroughEveryStepOfATaskWithParams)$'
mutate "a code that waited too long still counts" internal/worktask/worker.go \
  's.replace("judgedAt.Sub(*t.CodeShownAt) >= CodeLifetime", "judgedAt.Sub(*t.CodeShownAt) >= 1000*CodeLifetime")' $worktask -run '^TestACodeThatWaitedTooLongEndsTheTaskRefused$'
mutate "a wrong code is as good as the right one" internal/worktask/worker.go \
  's.replace("case !w.gate.Matches(codePurpose, message(t.ID, t.Kind, params), *t.CodeEntered):", "case false:")' $worktask -run '^TestAWrongCodeCostsATryAndThreeEndTheTask$'
mutate "a third wrong code leaves the task open" internal/worktask/worker.go \
  's.replace("if wrong >= Tries {", "if wrong > Tries {")' $worktask -run '^TestAWrongCodeCostsATryAndThreeEndTheTask$'
mutate "a worker without the key takes a task that needs a code" internal/worktask/worker.go \
  's.replace("k.Run == nil || (k.Highest == TierCode \x26\x26 !holdsKey)", "k.Run == nil")' $worktask -run '^TestAWorkerWithoutTheKeyLeavesATaskThatNeedsACodeToAWorkerThatHasIt$'
mutate "a claim of a stopped worker is taken again at once" internal/worktask/worker.go \
  's.replace("return now.Sub(*t.ClaimedAt) < limit", "return now.Sub(*t.ClaimedAt) < limit \x26\x26 false")' $worktask -run '^TestATaskAnotherWorkerHoldsDoesNotHoldBackTheNext$'
mutate "a claim of a stopped worker is never taken again" internal/worktask/worker.go \
  's.replace("return now.Sub(*t.ClaimedAt) < limit", "return now.Sub(*t.ClaimedAt) < 1000*limit")' $worktask -run '^TestATaskLeftRunningByAStoppedWorkerIsTakenAgainOnlyAfterItsClaimLapses$'
mutate "the cleaner removes a task that just ended" internal/worktask/worker.go \
  's.replace("KeepFinished.Seconds(),", "0.0,")' $worktask -run '^TestTheCleanerKeepsWhatIsOpenAndWhatEndedRecently$'
mutate "a request by the command line of the third tier needs no key" internal/worktask/command.go \
  's.replace("case tier == TierCode \x26\x26 !w.gate.HoldsKey():", "case false:")' $worktask -run '^TestACommandLineRequestIsRefusedForWhatNoWorkerCouldDo$'
mutate "the console takes a request with a login of any age" internal/httpapi/handlers_worker_tasks.go \
  's.replace("time.Since(p.ConfirmedAt) <= identity.ReauthWindow", "time.Since(p.ConfirmedAt) <= identity.ReauthWindow || true")' $app -run '^TestARequestForATaskNeedsWhatItsTierNeeds$'
mutate "the console asks no second factor for the third tier" internal/httpapi/handlers_worker_tasks.go \
  's.replace("if tier == worktask.TierCode {", "if false {")' $app -run '^TestATaskOfTheThirdTierRunsOnlyAfterTheCodeFromTheWorkersLog$'
mutate "any administrator enters the code of a task" internal/httpapi/handlers_worker_tasks.go \
  's.replace("SessionOnly(Permission(identity.PermSystemAdministrator)), s.handleWorkerTaskCode)", "SessionOnly(admin), s.handleWorkerTaskCode)")' $app -run '^TestATaskOfTheThirdTierRunsOnlyAfterTheCodeFromTheWorkersLog$'
mutate "a task is cancelled during maintenance" internal/httpapi/handlers_worker_tasks.go \
  's.replace("parts[5] == \"code\"", "parts[5] != \"\"")' $app -run '^TestATaskOfTheThirdTierRunsOnlyAfterTheCodeFromTheWorkersLog$'
mutate "admin:system is no scope a token may choose" internal/identity/scopes.go \
  's.replace("ScopeAccountWrite, ScopeAdminRead, ScopeAdminSystem, ScopeAdminWrite,\n}", "ScopeAccountWrite, ScopeAdminRead, ScopeAdminWrite,\n}")' $app -run '^TestAdminSystemIsAScopeATokenMayChoose$'
mutate "the jobs are a read of a session only again" internal/httpapi/handlers_console.go \
  's.replace("r.HandleFunc(\"GET /api/v1/admin/jobs\", admin, s.handleJobs)", "r.HandleFunc(\"GET /api/v1/admin/jobs\", SessionOnly(admin), s.handleJobs)")' $app -run '^TestATokenWithAdminSystemReadsWhatRunsTheInstallation$'
mutate "the configuration is a read of a session only again" internal/httpapi/handlers_running.go \
  's.replace("\"GET /api/v1/admin/configuration\", Permission(identity.PermAdministrator)", "\"GET /api/v1/admin/configuration\", SessionOnly(Permission(identity.PermAdministrator))")' $app -run '^TestATokenWithAdminSystemReadsWhatRunsTheInstallation$'
mutate "the workers are a read of a session only again" internal/httpapi/handlers_installation.go \
  's.replace("r.HandleFunc(\"GET /api/v1/admin/workers\", read,", "r.HandleFunc(\"GET /api/v1/admin/workers\", admin,")' $app -run '^TestATokenWithAdminSystemReadsWhatRunsTheInstallation$'
mutate "a member reads the system with admin:system" internal/httpapi/handlers_identity.go \
  's.replace("\"GET /api/v1/admin/system\", Permission(identity.PermAdministrator)", "\"GET /api/v1/admin/system\", Authenticated()")' $app -run '^TestAMembersTokenWithAdminSystemReadsNothingOfWhatRunsTheInstallation$'
mutate "the list of tasks of the worker is open to a member" internal/httpapi/handlers_worker_tasks.go \
  's.replace("r.HandleFunc(\"GET /api/v1/admin/worker-tasks\", admin,", "r.HandleFunc(\"GET /api/v1/admin/worker-tasks\", Authenticated(),")' $app -run '^TestAMembersTokenWithAdminSystemReadsNothingOfWhatRunsTheInstallation$'
mutate "a task step that failed makes the next round follow at once" internal/worker/loop.go \
  's.replace("l.Log.Warn(\"the tasks of the console could not be done this round\", \"error\", err)\n\t\treturn false", "l.Log.Warn(\"the tasks of the console could not be done this round\", \"error\", err)\n\t\treturn true")' $worker -run '^TestATaskIsFollowedByTheNextRoundAtOnce$'
mutate "a task step that hangs is never ended" internal/worker/loop.go \
  's.replace("did, err := within(ctx, cmp.Or(l.TaskLimit, TaskAtMost), l.Duties.Tasks)", "did, err := l.Duties.Tasks(ctx)")' $worker -run '^TestATaskStepThatHangsDoesNotEndTheRounds$'
mutate "the old tasks are removed every round" internal/worker/loop.go \
  's.replace("now.Sub(l.tasksCleanedAt) < TasksCleanEvery", "now.Sub(l.tasksCleanedAt) < 0")' $worker -run '^TestTheOldTasksAreRemovedOnceADay$'
mutate "a failed removal of the old tasks waits a whole day" internal/worker/loop.go \
  's.replace("l.Log.Warn(\"the old tasks could not be removed\", \"error\", err)\n\t\treturn", "l.Log.Warn(\"the old tasks could not be removed\", \"error\", err)\n\t\tl.tasksCleanedAt = now\n\t\treturn")' $worker -run '^TestTheOldTasksAreRemovedOnceADay$'
mutate "a worker without the key offers a task that needs a code" internal/worktask/worker.go \
  's.replace("k.Run == nil || (k.Highest == TierCode \x26\x26 !holdsKey)", "k.Run == nil")' $cmdpkg -run '^TestTheWorkerOffersTheKindsItCanRun$'
mutate "a worker without the owner does the tasks" cmd/kenwerk/worker_run.go \
  's.replace("func (d *workerDuties) Tasks(ctx context.Context) (bool, error) {\n\tif d.owner == nil {\n\t\treturn false, nil\n\t}\n", "func (d *workerDuties) Tasks(ctx context.Context) (bool, error) {\n")' $cmdpkg -run '^TestTheWorkerDoesTheOpenTaskAndNothingWithoutOne$'
mutate "settings that differ between nodes are not marked" internal/config/console.go \
  's.replace("if len(values) > 1 {", "if len(values) > 5 {")' ./internal/config/ -run '^TestOnlyTheSettingsThatMustAgreeAreMarkedWhenNodesDiffer$'
mutate "a node that reported nothing is compared with the others" internal/config/console.go \
  's.replace("if len(l) > 0 {\n\t\t\treported = append(reported, l)", "if true {\n\t\t\treported = append(reported, l)")' ./internal/config/ -run '^TestOnlyTheSettingsThatMustAgreeAreMarkedWhenNodesDiffer$'
mutate "a heartbeat without settings forgets those of the node" internal/app/ops.go \
  's.replace("settings = COALESCE(EXCLUDED.settings, nodes.settings)", "settings = EXCLUDED.settings")' $app -run '^TestANodeWritesItsSettingsOnceAndNotWithEveryHeartbeat$'
mutate "a node of an earlier release counts as one that reported" internal/app/processes.go \
  's.replace("p.Reported = settings != nil", "p.Reported = true")' $app -run '^TestASettingThatDiffersBetweenNodesIsMarked$'
# Spec 118, wave CS2b, after the access review: who approves, what a worker takes, what waits for a
# code, what the table takes from the application role, and what a change of rights does (D38 to D43).
mutate "the console asks for no admission before the second factor" internal/httpapi/handlers_worker_tasks.go \
  's.replace("if err := s.deps.WorkerTasks.Admit(r.Context(), in.Kind); err != nil {\n\t\ts.fail(w, r, err)", "if err := error(nil); err != nil {\n\t\ts.fail(w, r, err)")' $app -run '^TestARefusedRequestForATaskOfTheThirdTierSpendsNoSecondFactor$'
mutate "an admission is given with no worker running" internal/worktask/request.go \
  's.replace("if err := s.workerCan(ctx, kind); err != nil {", "if err := error(nil); err != nil {")' $worktask -run '^TestAdmitRefusesWhatARequestWouldRefuseForTheStateOfTheInstallation$'
mutate "an admission is given while a task of the kind is open" internal/worktask/request.go \
  's.replace("\tif open {", "\tif false {")' $worktask -run '^TestAdmitRefusesWhatARequestWouldRefuseForTheStateOfTheInstallation$'
mutate "an admission is given within the limit of the kind" internal/worktask/request.go \
  's.replace("return tooSoon(ctx, s.pool, *k)", "return nil")' $worktask -run '^TestAdmitRefusesWhatARequestWouldRefuseForTheStateOfTheInstallation$'
mutate "a request that names no asker is taken" internal/worktask/request.go \
  's.replace("!proof.Holds(tier) || a.Caller.UserID == uuid.Nil", "!proof.Holds(tier)")' $worktask -run '^TestARequestThatNamesNoAskerIsForbidden$'
mutate "SQL: the application role adds a request that names nobody" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("IF NEW.requested_by IS NULL THEN", "IF false THEN")' $worktask -run '^TestARequestOfTheApplicationRoleNamesItsAskerAndIsDatedByTheDatabase$'
mutate "SQL: the application role adds a request with a delay of its own" internal/db/migrations/0115_worker_tasks.sql \
  's.replace(" OR NEW.not_before IS NOT NULL THEN", " THEN")' $worktask -run '^TestARequestOfTheApplicationRoleNamesItsAskerAndIsDatedByTheDatabase$'
mutate "SQL: the application role dates a request itself" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("NEW.requested_at := clock_timestamp();\n        RETURN NEW;", "RETURN NEW;")' $worktask -run '^TestARequestOfTheApplicationRoleNamesItsAskerAndIsDatedByTheDatabase$'
mutate "a worker takes a task of a kind it does not list" internal/worktask/worker.go \
  's.replace("AND kind = ANY($2) AND", "AND (kind = ANY($2) OR true) AND")' $worktask -run '^TestATaskOfAKindThisWorkerDoesNotKnowIsLeftAloneAndDoesNotHoldBackTheNext$'
mutate "a worker offers a kind it has no way to run" internal/worktask/worker.go \
  's.replace("if k.Run == nil || (k.Highest == TierCode \x26\x26 !holdsKey) {", "if k.Highest == TierCode \x26\x26 !holdsKey {")' $worktask -run '^TestATaskOfAKindThisWorkerCannotRunIsLeftAlone$'
mutate "a task waiting for its code holds back the next" internal/worktask/worker.go \
  's.replace("if w.heldByAnother(t, now) || w.waitsForItsCode(t, now) {", "if w.heldByAnother(t, now) {")' $worktask -run '^TestATaskWaitingForItsCodeDoesNotHoldBackTheNext$'
mutate "a code that ran out is skipped like one that waits" internal/worktask/worker.go \
  's.replace("now.Sub(*t.CodeShownAt) < CodeLifetime\n}", "true\n}")' $worktask -run '^TestACodeThatWaitedTooLongEndsTheTaskWhileAnotherIsOpen$'
mutate "a code this process never wrote is skipped" internal/worktask/worker.go \
  's.replace("t.CodeEntered == nil \x26\x26 w.shown[t.ID] \x26\x26", "t.CodeEntered == nil \x26\x26")' $worktask -run '^TestARestartedWorkerSaysTheCodeAndThenDoesTheTaskBehindIt$'
mutate "a code that was entered is skipped like one that waits" internal/worktask/worker.go \
  's.replace("t.State == StateAwaitingCode \x26\x26 t.CodeEntered == nil \x26\x26 w.shown[t.ID]", "t.State == StateAwaitingCode \x26\x26 w.shown[t.ID]")' $worktask -run '^TestARightCodeSealsTheTaskAndItRuns$'
mutate "a restarted worker that said the code waits for the next round" internal/worktask/worker.go \
  's.replace("w.sayCode(t.ID, k.Words(params), w.gate.CodeOf(codePurpose, message(t.ID, t.Kind, params)))\n\t\treturn true, nil", "w.sayCode(t.ID, k.Words(params), w.gate.CodeOf(codePurpose, message(t.ID, t.Kind, params)))\n\t\treturn false, nil")' $worktask -run '^TestARestartedWorkerSaysTheCodeAndThenDoesTheTaskBehindIt$'
mutate "the requests of a person who lost a right stay" internal/worktask/leaving.go \
  's.replace("case slices.Contains(rightsEvents, m.Type):", "case false:")' $worktask -run '^TestARequestOfAPersonWhoLostWhatItsTierNeedsIsTakenBack$'
mutate "a group that is left is no change of rights" internal/worktask/leaving.go \
  's.replace("\"permission.global.revoked\", \"group.member_removed\", ", "\"permission.global.revoked\", ")' $app -run '^TestARequestOfAPersonRemovedFromTheGroupThatMadeThemSystemAdministratorIsTakenBack$'
mutate "the second tier needs only an administrator after a change of rights" internal/worktask/leaving.go \
  's.replace("if t >= TierFreshLogin {", "if false {")' $worktask -run '^TestARequestOfAPersonWhoLostWhatItsTierNeedsIsTakenBack$'
mutate "the first tier needs system administration after a change of rights" internal/worktask/leaving.go \
  's.replace("if t >= TierFreshLogin {", "if true {")' $worktask -run '^TestARequestOfTheFirstTierGoesWhenItsAskerIsNoLongerAnAdministrator$'
mutate "no kind judges the tier of a request after a change of rights" internal/worktask/leaving.go \
  's.replace("Judge(w.Kind, w.Params); err == nil {", "Judge(w.Kind, w.Params); err == nil \x26\x26 false {")' $worktask -run '^TestARequestOfTheFirstTierGoesWhenItsAskerIsNoLongerAnAdministrator$'
mutate "a request that no kind judges needs only an administrator" internal/worktask/leaving.go \
  's.replace("tier := TierCode\n", "tier := TierSession\n")' $worktask -run '^TestARequestThatNoKindJudgesAnyMoreStaysOnlyForASystemAdministrator$'
# Spec 118, wave CS2b, after the second review: approval before the second factor, an open restore,
# the time of a code, the clock and the lock of a kind (D43 to D45).
mutate "approval asks for no admission before the second factor" internal/httpapi/handlers_worker_tasks.go \
  's.replace("if err := s.deps.WorkerTasks.Admit(r.Context(), in.Kind); err != nil {\n\t\treturn err", "if err := error(nil); err != nil {\n\t\treturn err")' $app -run '^TestAnApprovalOfATaskTheInstallationRefusesSpendsNoSecondFactor$'
mutate "approval lets an administrator without system administration through before the second factor" internal/httpapi/handlers_worker_tasks.go \
  's.replace("\tif !held {", "\tif !held \x26\x26 false {")' $app -run '^TestAPlainAdministratorCannotApproveATaskOfTheSecondTierForAServiceAccount$'
mutate "an admission is given beside an open restore" internal/worktask/request.go \
  's.replace("if latest != nil \x26\x26 latest.Open() {", "if latest != nil \x26\x26 latest.Open() \x26\x26 false {")' $worktask -run '^TestAdmitRefusesWhileARestoreIsOpen$'
mutate "a code entered in time is judged at the time of the read" internal/worktask/worker.go \
  's.replace("if t.CodeEntered != nil \x26\x26 t.CodeEnteredAt != nil {", "if false {")' $worktask -run '^TestACodeEnteredInTimeIsNotLostToATaskThatRanFirst$'
mutate "a code entered after it ran out never runs out" internal/worktask/worker.go \
  's.replace("judgedAt = *t.CodeEnteredAt", "judgedAt = *t.CodeShownAt")' $worktask -run '^TestACodeEnteredAfterItRanOutIsRefused$'
mutate "SQL: the table does not date a code" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("NEW.code_entered_at := clock_timestamp();", "NEW.code_entered_at := NEW.code_entered_at;")' $worktask -run '^TestTheDatabaseDatesACodeWhenItIsEntered$'
mutate "SQL: the application role writes the date of a code" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("- \x27code_entered\x27 - \x27state\x27", "- \x27code_entered\x27 - \x27code_entered_at\x27 - \x27state\x27")' $worktask -run '^TestTheDatabaseDatesACodeWhenItIsEntered$'
mutate "SQL: a request is dated by the start of its transaction" internal/db/migrations/0115_worker_tasks.sql \
  's.replace("NEW.requested_at := clock_timestamp();", "NEW.requested_at := now();")' $worktask -run '^TestARequestIsDatedByTheClockAndNotByTheStartOfItsTransaction$'
mutate "a request reads the limit of its kind without the lock of the kind" internal/worktask/request.go \
  's.replace("if err := lockKind(ctx, tx, a.Kind); err != nil {", "if err := error(nil); err != nil {")' $worktask -run '^TestARequestTakesTheLockOfItsKindBeforeItReadsTheLimit$'
# Spec 122, wave PF2a: what the stress test measures. The waits of the pools, the wait and the run
# of each kind of job, and the lag of each consumer from its two moments (D40 to D43).
mutate "a negative duration is summed as it is" internal/metrics/histogram.go \
  's.replace("\ttook = max(took, 0)\n", "")' ./internal/metrics/ -run '^TestANegativeDurationCountsAsZero$'
mutate "an observation on a bound counts in the next bucket" internal/metrics/histogram.go \
  's.replace("bucket, _ := slices.BinarySearch(h.bounds, seconds)", "bucket, found := slices.BinarySearch(h.bounds, seconds)\n\tif found {\n\t\tbucket++\n\t}")' ./internal/metrics/ -run '^TestAnObservationOnABoundCountsInThatBucket$'
mutate "the buckets of a histogram are not cumulative" internal/metrics/histogram.go \
  's.replace("cumulative += s.perBucket[i].Load()", "cumulative = s.perBucket[i].Load()")' ./internal/metrics/ -run '^TestHistogramBucketsAreCumulative$'
mutate "an acquire that gave up is not timed" internal/db/db.go \
  's.replace("(time.Time); ok {\n\t\tq.waits.Observe", "(time.Time); ok \x26\x26 data.Err == nil {\n\t\tq.waits.Observe")' $db -run '^TestAnAcquireThatGivesUpIsTimedToo$'
mutate "the wait of every pool is shown under the pool of requests" internal/db/pools.go \
  's.replace("counter.waits, counter.pool = p.waits, c.String()", "counter.waits, counter.pool = p.waits, \"requests\"")' $db -run '^TestAWaitForAFullPoolShowsInThatPoolOnly$'
mutate "a job is timed as waiting at every claim" internal/jobs/jobs.go \
  's.replace("if j.firstClaim {", "if true {")' $jobs -run '^(TestAJobPutBackBecauseItWasTooEarlyIsNotTimedAsWaitingAgain|TestAJobAnAdministratorRetriesIsNotTimedAsWaitingAgain)$'
mutate "a job that is too early counts as a run" internal/jobs/jobs.go \
  's.replace("if !errors.Is(err, ErrNotYet) {\n\t\ts.runs.Observe", "if true {\n\t\ts.runs.Observe")' $jobs -run '^TestAJobPutBackBecauseItWasTooEarlyIsNotTimedAsWaitingAgain$'
mutate "the wait of a job is not read from its creation" internal/jobs/jobs.go \
  's.replace("extract(epoch FROM now() - created_at)::float8, started_at IS NULL", "extract(epoch FROM now() - now())::float8, started_at IS NULL")' $jobs -run '^TestAJobWaitIsTimedFromItsQueuingToItsFirstClaim$'
mutate "a failed event is timed as handled" internal/events/consumer.go \
  's.replace("if _, didFail := failed[e.pos]; !didFail {", "if true {")' $ev -run '^TestAFailedEventIsNotTimed$'
mutate "an event that succeeds on retry is not timed" internal/events/retries.go \
  's.replace("\t\t\tr.Lags.handled(c.Name, t.event)\n", "")' $ev -run '^TestAnEventThatSucceedsOnRetryIsTimedFromItsSequencing$'
mutate "an event of a batch is timed before the batch commits" internal/events/consumer.go \
  's.replace("\t\t\tfailed[e.pos] = cause\n\t\t}\n", "\t\t\tfailed[e.pos] = cause\n\t\t} else {\n\t\t\tr.Lags.handled(l.consumer.Name, e)\n\t\t}\n")' $ev -run '^TestAnEventOfABatchThatDoesNotCommitIsNotTimedYet$'
mutate "the sum of a histogram is not added up" internal/metrics/histogram.go \
  's.replace("math.Float64bits(math.Float64frombits(old)+seconds)", "math.Float64bits(math.Float64frombits(old))")' ./internal/metrics/ -run '^TestTheSumOfALongBacklogDoesNotOverflow$'
mutate "a total is typed as a gauge" internal/metrics/metrics.go \
  's.replace("kind = \"counter\"", "kind = \"gauge\"")' ./internal/metrics/ -run '^TestACounterIsWrittenWithTheTypeCounter$'
mutate "the lag of an event leaves out the handlers before it" internal/events/lags.go \
  's.replace("sinceRead := time.Since(e.readAt)", "sinceRead := time.Duration(0)")' $ev -run '^TestTheLagOfAnEventIncludesTheHandlersBeforeItInTheBatch$'
mutate "the time from the writing runs from the sequencing" internal/events/lags.go \
  's.replace("l.sinceWritten.Observe(consumer, e.writtenAge+sinceRead)", "l.sinceWritten.Observe(consumer, e.sequencedAge+sinceRead)")' $ev -run '^TestAHandledEventIsTimedFromItsSequencingAndFromItsWriting$'
mutate "the age of the oldest event runs from its sequencing" internal/events/upkeep.go \
  's.replace("min(w.created_at)", "min(w.sequenced_at)")' $ev -run '^TestTheAgeOfTheOldestEventPastACursorRunsFromItsWriting$'
mutate "metrics leave out the histograms" internal/httpapi/handlers_metrics.go \
  's.replace("histograms = s.deps.Histograms()", "histograms = nil")' $app -run '^TestMetricsShowTheTimingOfJobsAndEvents$'
mutate "the consumers of a node are not timed" internal/app/events.go \
  's.replace(", Lags: a.eventLags}", "}")' $app -run '^TestMetricsShowTheTimingOfJobsAndEvents$'

# Wave BW1 (spec 124): compressed and split assets. The choice of the encoding, where the
# server sends a copy and where it does not, and what the build writes.
webui=./internal/webui/
mutate "Brotli is not preferred to gzip when a browser takes both" internal/webui/encoding.go \
  's.replace("\t{Token: \"br\", Suffix: \".br\"},\n\t{Token: \"gzip\", Suffix: \".gz\"},", "\t{Token: \"gzip\", Suffix: \".gz\"},\n\t{Token: \"br\", Suffix: \".br\"},")' $webui
mutate "an encoding refused with weight 0 is still sent" internal/webui/encoding.go \
  's.replace("if weight > bestWeight {", "if weight >= bestWeight {")' $webui
mutate "a star does not let the other encodings in" internal/webui/encoding.go \
  's.replace("weight = weights[\"*\"]", "weight = 0")' $webui
mutate "a weight outside 0 to 1 is taken as written" internal/webui/encoding.go \
  's.replace("if err != nil || !(parsed >= 0 \x26\x26 parsed <= 1) {", "if err != nil {")' $webui
mutate "x-gzip is not read as gzip" internal/webui/encoding.go \
  's.replace("if name == \"x-gzip\" {", "if name == \"\" {")' $webui
mutate "a range is answered from the packed copy" internal/webui/webui.go \
  's.replace("if r.Header.Get(\"Range\") != \"\" || r.Header.Get(\"If-Match\") != \"\" {", "if r.Header.Get(\"If-Match\") != \"\" {")' $webui
mutate "an If-Match request is answered from the packed copy" internal/webui/webui.go \
  's.replace("if r.Header.Get(\"Range\") != \"\" || r.Header.Get(\"If-Match\") != \"\" {", "if r.Header.Get(\"Range\") != \"\" {")' $webui
mutate "a packed copy offers ranges it cannot serve" internal/webui/webui.go \
  's.replace("\tw.WriteHeader(http.StatusOK)\n\tif r.Method", "\th.Set(\"Accept-Ranges\", \"bytes\")\n\tw.WriteHeader(http.StatusOK)\n\tif r.Method")' $webui
mutate "a HEAD answer for a packed copy carries the body" internal/webui/webui.go \
  's.replace("if r.Method == http.MethodHead {\n\t\treturn true", "if false {\n\t\treturn true")' $webui
mutate "an answer about an asset does not say it varies by encoding" internal/webui/webui.go \
  's.replace("h.Add(\"Vary\", \"Accept-Encoding\")", "h.Add(\"X-Kept\", \"Accept-Encoding\")")' $webui
mutate "a packed copy is sent with the wrong length" internal/webui/webui.go \
  's.replace("strconv.FormatInt(info.Size(), 10)", "strconv.FormatInt(0*info.Size(), 10)")' $webui
mutate "a packed copy of a file with no known type is left to be guessed" internal/webui/webui.go \
  's.replace("return \"application/octet-stream\"", "return \"\"")' $webui
mutate "a file outside assets is kept as long as an asset" internal/webui/webui.go \
  's.replace("h.Set(\"Cache-Control\", publicFileMaxAge)", "h.Set(\"Cache-Control\", \"public, max-age=31536000, immutable\")")' $webui
mutate "a file outside assets has no tag" internal/webui/webui.go \
  's.replace("h.Set(\"ETag\", tag)", "_ = tag")' $webui
mutate "the tag of a file does not follow its bytes" internal/webui/webui.go \
  's.replace("sum := sha256.Sum256(data)\n\ttag :=", "sum := sha256.Sum256(data[:0])\n\ttag :=")' $webui
mutate "the preview matches any tag it is shown" internal/httpapi/handlers_files.go \
  's.replace("if listed == \"*\" || strings.TrimPrefix(listed, \"W/\") == want {", "if listed == \"*\" || strings.TrimPrefix(listed, \"W/\") == want || listed != \"\" {")' $httpapi -run '^TestAPreviewTagMatchesTheTagOrAStarAndNothingElse$'
mutate "the preview is not kept by the browser" internal/httpapi/handlers_files.go \
  's.replace("h.Set(\"X-Content-Type-Options\", \"nosniff\")\n\t\th.Set(\"Cache-Control\", \"private, no-cache\")", "h.Set(\"X-Content-Type-Options\", \"nosniff\")\n\t\th.Set(\"Cache-Control\", \"private, no-store\")")' $app -run '^TestAnOfficePreviewIsKeptByTheBrowserAndAMatchOfItsTagAnswers304$'
mutate "a match of the tag converts the file again" internal/httpapi/handlers_files.go \
  's.replace("if tagMatches(r.Header.Values(\"If-None-Match\"), tag) {", "if false {")' $app -run '^TestAnOfficePreviewIsKeptByTheBrowserAndAMatchOfItsTagAnswers304$'
mutate_web "the build writes a copy that is larger than the file" scripts/compress-assets.ts \
  's.replace("if (packed.length >= bytes.length) continue;", "")' scripts/compress-assets.test.ts
mutate_web "the build packs the copies it wrote before" scripts/compress-assets.ts \
  's.replace("if (COMPRESSED_SUFFIXES.some((suffix) => name.endsWith(suffix))) continue;", "")' scripts/compress-assets.test.ts
mutate_web "the vendor chunk takes the languages of the code highlighter" scripts/vendor-chunk.ts \
  's.replace("export const KEPT_OUT = [\x27highlight.js\x27, \x27lowlight\x27] as const;", "export const KEPT_OUT = [\x27lowlight\x27] as const;")' scripts/vendor-chunk.test.ts
mutate_web "a chunk that cannot be fetched is taken for a mistake in the code" src/chunk-load.ts \
  's.replace("throw new ChunkLoadError(error);", "throw error;")' src/chunk-load.test.ts

# Wave FX20: the picture of a space is checked on every view, like a file (ARC-167).
mutate "a space picture is kept for five minutes without a check" internal/httpapi/handlers_organising.go \
  's.replace("h.Set(\"Cache-Control\", \"private, no-cache\")", "h.Set(\"Cache-Control\", \"private, max-age=300\")")' $app -run '^TestASpacePictureIsKeptButAskedAboutBeforeEachUse$'
mutate "a space picture has one tag whatever its bytes" internal/httpapi/handlers_organising.go \
  's.replace("picture.SHA256", "\"fixed\"")' $app -run '^TestANewSpacePictureChangesItsTag$'
# Wave FX20: the searches of rules in the background have slots of their own, sized by their pool.
mutate "a search in the background takes the slots of people" internal/search/search.go \
  's.replace("b := s.budgets[db.ClassOf(ctx)]", "b := s.budgets[db.Requests]")' ./internal/search/ -run '^(TestSearchesInTheBackgroundAndOfPeopleDoNotShareSlots|TestASlotGoesBackToTheBudgetItCameFrom)$'
mutate "a search in the background waits no longer than a person" internal/search/search.go \
  's.replace("patience := backgroundPatience", "patience := slotPatience")' ./internal/search/ -run '^TestTheSlotsOfEachClassFollowItsPool$'
mutate "the slots of every class follow the pool of people" internal/search/search.go \
  's.replace("max(connections(class)/searchShare, 1)", "max(connections(db.Requests)/searchShare, 1)")' ./internal/search/ -run '^TestTheSlotsOfEachClassFollowItsPool$'
# Wave FX20: whatever removes ids of accepted calls takes their locks in the order of their keys.
mutate "the clean-up of old ids takes its locks in any order" internal/automation/incoming.go \
  's.replace("WHERE seen_at < now() - make_interval(secs => $1)\n\t\t\tORDER BY hook_id, message_id FOR UPDATE)", "WHERE seen_at < now() - make_interval(secs => $1)\n\t\t\tFOR UPDATE)")' $app -run '^TestWhateverRemovesSeenCallsLocksThemInTheOrderOfTheirKeys$'
mutate "the end of an address takes the locks of its ids in any order" internal/automation/incoming.go \
  's.replace("WHERE hook_id = (SELECT id FROM automation_hooks WHERE rule_id = $1)\n\t\t\tORDER BY hook_id, message_id FOR UPDATE)", "WHERE hook_id = (SELECT id FROM automation_hooks WHERE rule_id = $1)\n\t\t\tFOR UPDATE)")' $app -run '^TestWhateverRemovesSeenCallsLocksThemInTheOrderOfTheirKeys$'
mutate "a rule is deleted before the ids of its calls are forgotten" internal/automation/service.go \
  's.replace("\t\tif err := forgetSeenCalls(ctx, tx, id); err != nil {\n\t\t\treturn err\n\t\t}\n\t\tif _, err := tx.Exec(ctx, \"DELETE FROM automation_rules WHERE id = $1\", id)", "\t\tif _, err := tx.Exec(ctx, \"DELETE FROM automation_rules WHERE id = $1\", id)")' $app -run '^TestWhateverRemovesSeenCallsLocksThemInTheOrderOfTheirKeys$'
mutate "an address goes before the ids of its calls are forgotten" internal/automation/service.go \
  's.replace("\tif err := forgetSeenCalls(ctx, tx, ruleID); err != nil {\n\t\treturn err\n\t}\n\tif _, err := tx.Exec(ctx, \"DELETE FROM automation_hooks WHERE rule_id = $1\", ruleID)", "\tif _, err := tx.Exec(ctx, \"DELETE FROM automation_hooks WHERE rule_id = $1\", ruleID)")' $app -run '^TestWhateverRemovesSeenCallsLocksThemInTheOrderOfTheirKeys$'
# Wave FX20: a run ends only from the states that lead to its end, and the clean-up of uploads clears
# a run only while it is still due.
mutate "a job ends a run whatever state it is in" internal/exchange/import.go \
  's.replace("WHERE id = $1 AND state = $6", "WHERE id = $1 AND $6::text IS NOT NULL")' $app -run '^TestAJobThatEndsAfterItsRunMovedOnChangesNothing$'
mutate "a read ends a run that is carried out" internal/exchange/import.go \
  's.replace("return importEnd{from: importReading, state: state, cause: cause}", "return importEnd{from: importRunning, state: state, cause: cause}")' $app -run '^(TestAReadThatFailsDoesNotEndARunThatIsBeingCarriedOut|TestOneChangedByteStopsABundle)$'
mutate "a carry-out ends a run that is read" internal/exchange/import.go \
  's.replace("return importEnd{from: importRunning, state: state, cause: cause}", "return importEnd{from: importReading, state: state, cause: cause}")' $app -run '^TestAFailedConfluenceImportCanBeStartedAgain$'
mutate "the clean-up removes the upload of a run it did not change" internal/exchange/import.go \
  's.replace("if tag.RowsAffected() == 0 {\n\t\t\treturn nil\n\t\t}\n\t\tif err := wipeCredential(", "_ = tag\n\t\tif err := wipeCredential(")' $app -run '^TestACleanUpLeavesARunThatWasTakenUpAgainAfterItWasListed$'
mutate "a first read that no job makes is cleared at once" internal/exchange/import.go \
  's.replace("const stuckReadLimit = 2 * time.Hour", "const stuckReadLimit = 15 * time.Minute")' $app -run '^TestAFirstReadThatNoJobMakesIsClearedWithItsUpload$'
mutate "a first read is cleared while its job waits" internal/exchange/import.go \
  's.replace("AND created_at < now() - $7::interval\n\t\tAND ` + noReadJobWaits + `))", "AND created_at < now() - $7::interval))")' $app -run '^TestAFirstReadThatNoJobMakesIsClearedWithItsUpload$'
mutate "a first read that was cleared says nothing of why" internal/exchange/import.go \
  's.replace("const staleReadReason = \"The file was not read in time, so the upload was removed. Upload it again.\"", "const staleReadReason = \"\"")' $app -run '^TestAFirstReadThatNoJobMakesIsClearedWithItsUpload$'
# Wave FX20: the clean-up tests a run after it holds its row, a run without its upload is not started,
# a carry-out that comes late writes nothing, and the clean-up is recorded.
mutate "the clean-up tests a run before it holds the row" internal/exchange/import.go \
  's.replace("`SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, run.ID).Scan(&locked)", "`SELECT 1 FROM import_runs WHERE id = $1`, run.ID).Scan(&locked)")' $app -run '^TestACleanUpSeesACountThatWasOrderedWhileItWaitedForTheRun$'
mutate "a run whose upload was cleared is started" internal/exchange/import.go \
  's.replace("WHERE id = $1 AND object_key <> \x27\x27 AND (state = ANY($2)", "WHERE id = $1 AND (state = ANY($2)")' $app -run '^TestARunWhoseUploadWasClearedMeanwhileIsNotStarted$'
mutate "a carry-out that comes late writes its pages" internal/exchange/import.go \
  's.replace("if owns, err := s.ownsRun(ctx, j, run.ID, importRunning); err != nil || !owns {", "if owns, err := true, error(nil); err != nil || !owns {").replace("\tif !owns {\n\t\treturn errNotOwned\n\t}", "\tif !owns \x26\x26 false {\n\t\treturn errNotOwned\n\t}")' $app -run '^TestACarryOutThatComesLateWritesNoPages$'
mutate "the clean-up of an upload is not audited" internal/exchange/import.go \
  's.replace("if err := s.recordPurge(ctx, tx, run); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run '^TestTheCleanUpOfAnUploadIsRecordedWithoutNames$'
mutate "the clean-up of an upload queues no event" internal/exchange/import.go \
  's.replace("map[string]any{\"import\": run.ID})); err != nil {\n\t\treturn err\n\t}\n\t_, err := outbox.Enqueue(ctx, tx, action, map[string]any{\"import_id\": run.ID, \"space_id\": run.SpaceID})\n\treturn err", "map[string]any{\"import\": run.ID})); err != nil {\n\t\treturn err\n\t}\n\treturn nil")' $app -run '^TestTheCleanUpOfAnUploadIsRecordedWithoutNames$'
# Wave FX22: the heartbeat and the end of a job match the claim that started it (spec 122, D50).
mutate "a holder renews the heartbeat of a job claimed again" internal/jobs/jobs.go \
  's.replace("\"UPDATE jobs SET heartbeat_at = now() WHERE id = $1 AND \"+heldBy, j.ID, j.claimedAt", "\"UPDATE jobs SET heartbeat_at = now() WHERE id = $1 AND status = \x27running\x27 AND $2::timestamptz IS NOT NULL\", j.ID, j.claimedAt")' $jobs -run '^TestAFrozenHolderCannotRenewTheHeartbeatOfAJobClaimedAgain$'
mutate "a holder ends a job claimed again" internal/jobs/jobs.go \
  's.replace("WHERE id = $1 AND status = \x27running\x27 AND started_at = $4\"", "WHERE id = $1 AND status = \x27running\x27 AND $4::timestamptz IS NOT NULL\"")' $jobs -run '^TestAFrozenHolderCannotEndAJobClaimedAgain$'
mutate "a holder queues a job claimed again once more" internal/jobs/jobs.go \
  's.replace("WHERE id = $1 AND status = \x27running\x27 AND started_at = $3`", "WHERE id = $1 AND status = \x27running\x27 AND $3::timestamptz IS NOT NULL`")' $jobs -run '^TestAFrozenHolderCannotEndAJobClaimedAgain$'
mutate "a holder that was cut short settles a job claimed again" internal/jobs/jobs.go \
  's.replace("\"status = \x27running\x27 AND started_at = @claim\"", "\"status = \x27running\x27 AND @claim::timestamptz IS NOT NULL\"")' $jobs -run '^TestAFrozenHolderCannotEndAJobClaimedAgain$'
mutate "an earlier claim still holds a job" internal/jobs/jobs.go \
  's.replace("\"SELECT 1 FROM jobs WHERE id = $1 AND \"+heldBy+\" FOR SHARE\"", "\"SELECT 1 FROM jobs WHERE id = $1 AND status = \x27running\x27 AND $2::timestamptz IS NOT NULL FOR SHARE\"")' $jobs -run '^TestOnlyTheCurrentClaimHoldsAJob$'
# Wave FX22: an import run is written only by the job queued for it last, and a job's end takes the
# upload along only once it is written (spec 119, D49).
mutate "a run names no job when it is started" internal/exchange/import.go \
  's.replace("UPDATE import_runs SET state = $3, job_id = $6 WHERE", "UPDATE import_runs SET state = $3, job_id = job_id WHERE")' $app -run '^TestARetriedCarryOutOfARunThatWentOnInAnotherJobEndsNothing$'
mutate "any job ends a run" internal/exchange/import.go \
  's.replace("WHERE id = $1 AND state = $6 AND `+ownedBy(\"$7\"),", "WHERE id = $1 AND state = $6 AND $7::uuid IS NOT NULL`,")' $app -run '^(TestARetriedCarryOutOfARunThatWentOnInAnotherJobEndsNothing|TestACarryOutThatEndsAfterAnotherJobTookTheRunWritesNothing)$'
mutate "the end of a run tests its job before it holds the run" internal/exchange/import.go \
  's.replace("\tif locked, err := lockRun(ctx, tx, run.ID, forWrite); err != nil || !locked {\n\t\treturn false, err\n\t}\n\t// A run that is done", "\t// A run that is done")' $app -run '^TestACarryOutThatEndsAfterAnotherJobTookTheRunWritesNothing$'
mutate "a job whose claim was taken over ends its run" internal/exchange/import.go \
  's.replace("held, err := s.jobs.Holds(finish, tx, j)\n\t\tif err != nil || !held {", "held, err := s.jobs.Holds(finish, tx, j)\n\t\tif err != nil || !held \x26\x26 false {")' $app -run '^TestACarryOutWhoseClaimWasTakenOverEndsNothing$'
mutate "an end that was not written removes the upload" internal/exchange/import.go \
  's.replace("if ended \x26\x26 end.dropUpload {", "if end.dropUpload {")' $app -run '^TestAReadThatFailsAfterItsRunWentOnLeavesTheUpload$'
mutate "an end that takes the upload along queues no removal" internal/exchange/import.go \
  's.replace("if end.dropUpload \x26\x26 run.objectKey != \"\" {", "if false \x26\x26 run.objectKey != \"\" {")' $app -run '^TestARetriedCarryOutOfARunThatWentOnInAnotherJobEndsNothing$'
mutate "a page of a job that lost the run is written" internal/exchange/confluence.go \
  's.replace("return w.s.requireRunning(ctx, tx, w.job, w.run.ID, forShare)", "return nil")' $app -run '^TestAPageOfAJobThatLostTheRunIsNotWritten$'
mutate "a page tests its job before it holds the run" internal/exchange/confluence.go \
  's.replace("\tlocked, err := lockRun(ctx, tx, runID, mode)\n\tif err != nil {\n\t\treturn err\n\t}\n\tif !locked {\n\t\treturn errNotOwned\n\t}\n", "\tvar err error\n")' $app -run '^TestAPageOfAJobThatLostTheRunIsNotWritten$'
mutate "a job that lost the run makes its space" internal/exchange/confluence.go \
  's.replace("if err := s.requireRunning(ctx, tx, j, run.ID, forWrite); err != nil {", "if err := s.requireRunning(ctx, tx, j, run.ID, forWrite); err != nil \x26\x26 false {")' $app -run '^TestAJobThatLostTheRunMakesNoSpace$'
mutate "a carry-out a stopped worker left is not settled" internal/exchange/exchange.go \
  's.replace("jb.OnInterrupted(JobKindImport, s.settleCarryOut)", "")' $app -run '^TestACarryOutAStoppedWorkerLeftEndsItsRunAsFailed$'
mutate "a read a stopped worker left is not settled" internal/exchange/exchange.go \
  's.replace("jb.OnInterrupted(JobKindImportRead, s.settleRead)", "")' $app -run '^TestAReadAStoppedWorkerLeftIsSettled$'
mutate "a settled carry-out that cannot go on keeps its upload" internal/exchange/import_settle.go \
  's.replace("} else {\n\t\tend = end.withoutUpload()\n\t}", "}")' $app -run '^TestACarryOutAStoppedWorkerLeftEndsItsRunAsFailed$'
# Wave FX22: the purge of a space forgets the call ids of its rules in key order (spec 121, D195).
mutate "the purge of a space leaves the call ids of its rules to the cascade" internal/app/app.go \
  's.replace("\ta.spaces.BeforePurge(a.automation.ForgetRulesOfSpace)\n", "")' $app -run '^TestThePurgeOfASpaceForgetsTheIdsOfItsRulesInTheOrderOfTheirKeys$'
# Wave FX22: a confirmed space picture costs one row, not a read of the file (spec 011, D40).
mutate "the hash of a space picture is read from its file" internal/spaces/settings.go \
  's.replace("if sum := hashOfIconKey(id, key); sum != \"\" {", "if sum := \"\"; sum != \"\" {")' $app -run '^TestAConfirmedSpacePictureIsNotReadAgain$'
mutate "a confirmed space picture is opened before it is answered" internal/httpapi/handlers_organising.go \
  's.replace("if anyTagMatches(r.Header.Get(\"If-None-Match\"), etag) {", "if false {")' $app -run '^TestAConfirmedSpacePictureIsNotReadAgain$'
mutate "a replaced space picture is kept" internal/spaces/settings.go \
  's.replace("return storage.QueueDeletion(ctx, tx, old)", "_ = storage.QueueDeletion\n\treturn nil")' $app -run '^TestAReplacedSpacePictureIsQueuedForRemoval$'
mutate "a space picture is written under one key" internal/spaces/settings.go \
  's.replace("return iconKeyPrefix(id) + sum + \"-\" + ids.New().String()", "return iconKeyPrefix(id) + sum")' $app -run '^TestAReplacedSpacePictureIsQueuedForRemoval$'

# Wave FX22, after the review: each write of an import checks the claim of its job, a page holds its
# space before its run, the hand-over is fenced, and the list of unused files knows every stored file.
mutate "a page of a job whose claim was taken over is written" internal/exchange/confluence.go \
  's.replace("\tif !claimed {\n\t\treturn errNotOwned", "\tif !claimed \x26\x26 false {\n\t\treturn errNotOwned")' $app -run '^TestAPageOfAJobWhoseClaimWasTakenOverIsNotWritten$'
mutate "a page holds its run before its space" internal/exchange/confluence.go \
  's.replace("\tif err := spaces.HoldKey(ctx, tx, w.spaceID); err != nil {\n\t\treturn err\n\t}\n", "")' $app -run '^TestAPageWaitsForItsSpaceBeforeItHoldsTheRun$'
mutate "a hand-over after another job took the run queues a job" internal/exchange/confluence.go \
  's.replace("WHERE id = $1 AND state = $4 AND `+ownedBy(\"$5\"),", "WHERE id = $1 AND state = $4 AND $5::uuid IS NOT NULL`,")' $app -run '^TestAHandOverAfterAnotherJobTookTheRunQueuesNothing$'
mutate "a hand-over whose claim was taken over queues a job" internal/exchange/confluence.go \
  's.replace("\t\tif !held {\n\t\t\treturn errNotOwned\n\t\t}\n\t\tif _, err := lockRun(", "\t\tif !held \x26\x26 false {\n\t\t\treturn errNotOwned\n\t\t}\n\t\tif _, err := lockRun(")' $app -run '^TestAHandOverWhoseClaimWasTakenOverQueuesNothing$'
mutate "an earlier claim is still claimed" internal/jobs/jobs.go \
  's.replace("\"SELECT EXISTS (SELECT 1 FROM jobs WHERE id = $1 AND \"+heldBy+\")\"", "\"SELECT EXISTS (SELECT 1 FROM jobs WHERE id = $1 AND status = \x27running\x27 AND $2::timestamptz IS NOT NULL)\"")' $jobs -run '^TestOnlyTheCurrentClaimIsClaimed$'
mutate "the list of unused files does not know space pictures" internal/console/console.go \
  's.replace("\n\t\tUNION SELECT icon_object FROM spaces WHERE icon_object <> \x27\x27", "")' $app -run '^TestTheConsoleNeverListsALiveSpacePictureOrImportUploadAsUnused$'
mutate "the list of unused files does not know the uploads of imports" internal/console/console.go \
  's.replace("\n\t\tUNION SELECT object_key FROM import_runs WHERE object_key <> \x27\x27", "")' $app -run '^TestTheConsoleNeverListsALiveSpacePictureOrImportUploadAsUnused$'
mutate "the list of unused files does not know the files of exports" internal/console/console.go \
  's.replace("\n\t\tUNION SELECT object_key FROM export_runs WHERE object_key <> \x27\x27", "")' $app -run '^TestTheConsoleNeverListsALiveSpacePictureOrImportUploadAsUnused$'

# Asking the server less (spec 124, wave BW2): the search box, the pulse and the tree filter.
mutate_web "the search box asks the server for one letter" src/components/quick-local.ts \
  's.replace("MIN_SERVER_CHARS = 2", "MIN_SERVER_CHARS = 1")' src/components/quick-local.test.ts
mutate_web "the search box asks at once, without a pause" src/components/quick-local.ts \
  's.replace("QUICK_PAUSE_MS = 350", "QUICK_PAUSE_MS = 0")' src/components/quick-local.test.ts
mutate_web "the search box shows rows of an older word as the answer" src/components/quick-local.ts \
  's.replace("long && here === server.typed && server.isSuccess && !server.isPlaceholderData", "long && server.isSuccess")' src/components/quick-local.test.ts
mutate_web "a request cannot be ended by the page" src/api.ts \
  's.replace("if (call.signal) init.signal = call.signal;", "")' src/api.test.ts
mutate_web "a poll draws a new wait on every render" src/polling.ts \
  's.replace("if (spread === undefined) {", "if (true) {")' src/polling.test.ts
mutate_web "a pulse of a peer tab dated in the future holds the tab back" src/pulse.ts \
  's.replace("Math.min(message.at, now)", "message.at")' src/pulse.test.ts
mutate_web "a pulse is compared with the held documents only when it is new" src/pulse.ts \
  's.replace("  applyPulse(client, pulse);\n  sharing?.share(pulse);", "  if (client.getQueryCache().findAll({ queryKey: [\x27pulse\x27] }).length === 0) applyPulse(client, pulse);\n  sharing?.share(pulse);")' src/pulse.test.ts
mutate_web "a pulse a peer fetched is never compared with the held documents" src/pulse.ts \
  's.replace("applyPulse(client, message.pulse);", "")' src/pulse.test.ts
mutate_web "a pulse crosses to a tab of another person" src/pulse.ts \
  's.replace("`kenwerk.pulse.${person}`", "`kenwerk.pulse`")' src/pulse.test.ts
mutate_web "a pulse of the wrong shape is believed" src/pulse.ts \
  's.replace("!isCount(unread) || ", "")' src/pulse.test.ts
mutate_web "a moved appearance is not asked for again" src/pulse.ts \
  's.replace("held.appearance.revision !== pulse.appearance", "false")' src/pulse.test.ts
mutate_web "a moved header and footer is not asked for again" src/pulse.ts \
  's.replace("held.headerFooter.version !== pulse.header_footer", "false")' src/pulse.test.ts
mutate_web "the filter of the tree answers past what the server shows" src/components/tree-local.ts \
  's.replace("if (matching.length > MOST_FOUND) return null;", "")' src/components/tree-local.test.ts
mutate_web "the browser answers the view of the pages the person visited" src/components/tree-local.ts \
  's.replace("if (view === \x27visited\x27 || view === \x27changed\x27) return null;", "")' src/components/tree-local.test.ts
mutate_web "a branch that was not brought counts as held" src/components/tree-local.ts \
  's.replace("nodes.every((n) => !n.has_children || parents.has(n.id))", "true")' src/components/tree-local.test.ts
mutate_web "a level that goes on counts as held" src/components/tree-local.ts \
  's.replace("if (more.length > 0) return false;", "")' src/components/tree-local.test.ts
mutate_web "the filter of the tree tells capitals apart" src/components/tree-local.ts \
  's.replace("const needle = text.trim().toLowerCase();", "const needle = text.trim();")' src/components/tree-local.test.ts
mutate_web "the tree shows the answer of the server for older text" src/components/tree-local.ts \
  's.replace("if (asksServer && serverSettled && server) return server;", "if (asksServer && server) return server;")' src/components/tree-local.test.ts
mutate "a pulse keeps a session alive" internal/httpapi/handlers_pulse.go \
  's.replace("return r.Method == http.MethodGet \x26\x26 r.URL.Path == pulsePath", "return false")' $app -run '^TestAPulseWritesNothingAndKeepsNoSessionAlive$'
mutate "the pulse names the header and footer to someone who may not read them" internal/httpapi/handlers_pulse.go \
  's.replace("if err != nil || !may {", "_ = may\n\tif err != nil {")' $app -run '^TestThePulseCarriesTheVersionOfTheHeaderAndFooterOnlyToWhoMayReadThem$'
mutate "the pulse names one appearance whatever it holds" internal/httpapi/handlers_appearance.go \
  's.replace("sum := sha256.Sum256(raw)", "sum := sha256.Sum256(raw[:0])")' $app -run '^TestThePulseNamesTheRevisionOfTheAppearanceAndMovesWithIt$'
mutate "the pulse names a header and footer that is off" internal/headerfooter/headerfooter.go \
  's.replace("on, v, err := s.readersView(ctx)\n\tif err != nil || !on {\n\t\treturn \"\", err\n\t}\n\treturn v.Version, nil", "_, v, err := s.readersView(ctx)\n\tif err != nil {\n\t\treturn \"\", err\n\t}\n\treturn v.Version, nil")' $app -run '^TestThePulseStillAnswersWhileTheHeaderAndFooterAreOff$'
mutate "a quick search goes on after the browser gave up" internal/httpapi/handlers_reading.go \
  's.replace("err = s.deps.Search.Within(r.Context(), func(tx pgx.Tx) error {\n\t\treturn s.quickGroups(r.Context(), tx,", "err = s.deps.Search.Within(context.WithoutCancel(r.Context()), func(tx pgx.Tx) error {\n\t\treturn s.quickGroups(context.WithoutCancel(r.Context()), tx,")' $app -run '^TestASearchTheBrowserGivesUpOnEndsItsStatementAtOnce$'
mutate "a request the browser gave up on is logged as an error and counted as a 5xx" internal/httpapi/server.go \
  's.replace("if s.answerBusyPool(w, r) || s.answerClientGone(w, r, err) {", "if s.answerBusyPool(w, r) {")' $app -run '^TestARequestTheBrowserGaveUpOnIsNeitherAnErrorNorAServerFailure$'
mutate "the lookup of the session of a request the browser gave up on is logged as an error and counted as a 5xx" internal/httpapi/middleware.go \
  's.replace("if s.answerBusyPool(w, r) || s.answerClientGone(w, r, err) {", "if s.answerBusyPool(w, r) {")' $app -run '^TestARequestTheBrowserGaveUpOnIsNeitherAnErrorNorAServerFailure$'
mutate "an error of cancelling counts as the browser leaving while it is still there" internal/httpapi/server.go \
  's.replace(" || !errors.Is(r.Context().Err(), context.Canceled) {", " {")' $httpapi -run '^TestACancelledErrorWhileTheBrowserIsStillThereIsAnErrorAndA500$'
mutate "a request that ran out of its own time counts as the browser leaving" internal/httpapi/server.go \
  's.replace("!errors.Is(r.Context().Err(), context.Canceled)", "r.Context().Err() == nil")' $httpapi -run '^TestARequestThatRanOutOfTimeIsStillAnErrorAndA500$'
mutate "every error of a request the browser left counts as the browser leaving" internal/httpapi/server.go \
  's.replace("if !errors.Is(err, context.Canceled) || !errors.Is(r.Context().Err(), context.Canceled) {", "if !errors.Is(r.Context().Err(), context.Canceled) {")' $httpapi -run '^TestAnotherErrorOfARequestTheBrowserGaveUpOnIsStillAnErrorAndA500$'
mutate "a token without content:read learns the version of the header and footer" internal/httpapi/handlers_pulse.go \
  's.replace("!p.Holds(routeScopes[\"GET /api/v1/header-footer\"])", "!p.Holds(routeScopes[\"GET /api/v1/header-footer\"]) \x26\x26 false")' $app -run '^TestAPulseOfATokenWithoutContentReadCarriesNoVersionOfTheHeaderAndFooter$'
mutate_web "the part around the open page is left out of the levels that go on" src/components/tree-data.ts \
  's.replace("const parts = [held.start, ...held.branches, held.around, ...held.rest];", "const parts = [held.start, ...held.branches, ...held.rest];")' src/components/tree-data.test.ts
mutate_web "a level the reader asked for to its end still shows as going on" src/components/tree-data.ts \
  's.replace("(reached.get(m.parent) ?? -1) < m.offset", "true")' src/components/tree-data.test.ts
mutate_web "the marked row of the box is looked up by anything but its page" src/components/quick-local.ts \
  's.replace("rows.findIndex((row) => row.id === markedId)", "rows.findIndex((row) => row.id !== markedId)")' src/components/quick-local.test.ts
mutate_web "a pulse is posted on a channel that is closed" src/pulse.ts \
  's.replace("if (isOpen) channel.postMessage", "if (true) channel.postMessage")' src/pulse.test.ts
mutate_web "the pulse of one person is kept under the key of everyone" src/pulse.ts \
  's.replace("[\x27pulse\x27, person] as const", "[\x27pulse\x27] as const")' src/pulse.test.ts

# Wave AT1 (spec 127, D35 to D44): a request reaches a template only through its slots, each read as
# its own kind and nothing else, and a rule from a template takes nothing but the catalogue's steps.
mutate "a choice that is no slot of the template is let through" internal/automation/template_build.go \
  's.replace("if !slices.ContainsFunc(tpl.Slots, func(s Slot) bool { return s.Name == name }) {", "if !slices.ContainsFunc(tpl.Slots, func(s Slot) bool { return s.Name == name }) \x26\x26 false {")' ./internal/automation/ -run '^(TestAChoiceCannotNameAField|TestAChoiceCannotCarryAStepATriggerAnAccountOrAScope)$'
mutate "a text choice may hold a control character" internal/automation/template_build.go \
  's.replace(" || holdsUnsafeCharacter(text, \"\")", "")' ./internal/automation/ -run '^TestATextChoiceIsOneLineOfPlainTextOfALimitedLength$'
mutate "a text choice has no length limit" internal/automation/template_build.go \
  's.replace("utf8.RuneCountInString(text) > slot.limit() || ", "")' ./internal/automation/ -run '^TestATextChoiceIsOneLineOfPlainTextOfALimitedLength$'
mutate "an id choice may be the nil id" internal/automation/template_build.go \
  's.replace("return id, err == nil \x26\x26 id != uuid.Nil", "return id, err == nil")' ./internal/automation/ -run '^(TestAnIdChoiceMustBeAnIdOfThePersonOrThingAsked|TestAListChoiceHoldsOneToTwentyDistinctIds)$'
mutate "an id choice may be written in another form" internal/automation/template_build.go \
  's.replace("if len(text) != len(uuid.Nil.String()) {", "if false {")' ./internal/automation/ -run '^(TestAnIdChoiceMustBeAnIdOfThePersonOrThingAsked|TestAListChoiceHoldsOneToTwentyDistinctIds)$'
mutate "a list choice may name a person twice" internal/automation/template_build.go \
  's.replace("!ok || slices.Contains(ids, id)", "!ok")' ./internal/automation/ -run '^TestAListChoiceHoldsOneToTwentyDistinctIds$'
mutate "a list choice has no upper size" internal/automation/template_build.go \
  's.replace(" || len(texts) == 0 || len(texts) \x3e maxChoiceIDs {", " || len(texts) == 0 {")' ./internal/automation/ -run '^TestAListChoiceHoldsOneToTwentyDistinctIds$'
mutate "a list choice may be empty" internal/automation/template_build.go \
  's.replace(" || len(texts) == 0 || len(texts) \x3e maxChoiceIDs {", " || len(texts) \x3e maxChoiceIDs {")' ./internal/automation/ -run '^TestAListChoiceHoldsOneToTwentyDistinctIds$'
mutate "a days choice has no upper limit" internal/automation/template_build.go \
  's.replace(" || days < 1 || days \x3e maxChoiceDays {", " || days < 1 {")' ./internal/automation/ -run '^TestADaysChoiceIsAWholeNumberOfDays$'
mutate "a days choice may be zero" internal/automation/template_build.go \
  's.replace(" || days < 1 || days \x3e maxChoiceDays {", " || days \x3e maxChoiceDays {")' ./internal/automation/ -run '^TestADaysChoiceIsAWholeNumberOfDays$'
mutate "a template is built for a place its trigger is not heard in" internal/automation/template_build.go \
  's.replace("if !tpl.usableIn(place) {", "if false {")' ./internal/automation/ -run '^TestATemplateIsBuiltOnlyWhereItsTriggerIsHeard$'
mutate "a rule from a template may bring a definition of its own" internal/automation/template_create.go \
  's.replace("if !req.Definition.isBlank() {", "if false {")' $app -run '^TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi$'
mutate "a rule from a template may name an account" internal/automation/template_create.go \
  's.replace("if asked.AccountID != nil || asked.TakeOver", "if asked.TakeOver")' $app -run '^(TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi|TestAServiceAccountCannotBeChosenThroughATemplate)$'
mutate "a rule from a template may take over a rule" internal/automation/template_create.go \
  's.replace("|| asked.TakeOver || asked.ConfirmDangerous", "|| asked.ConfirmDangerous")' $app -run '^TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi$'
mutate "a rule from a template may bring a confirmation" internal/automation/template_create.go \
  's.replace("asked.ConfirmDangerous != \"\" || ", "")' $app -run '^TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi$'
mutate "a rule from a template may be switched on at once" internal/automation/template_create.go \
  's.replace("if asked.Enabled {", "if false {")' $app -run '^TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi$'
mutate "a rule from a template is made without the rule on rules" internal/automation/template_create.go \
  's.replace("\tif err := s.mayManage(ctx, c, spaceID); err != nil {\n\t\treturn Rule{}, err\n\t}\n\tin, err := inputFromTemplate", "\tin, err := inputFromTemplate")' $app -run '^TestSomeoneWhoMayNotManageRulesCannotMakeOneFromATemplate$'
mutate "choices without a template are dropped" internal/automation/template_create.go \
  's.replace("return r.Choices != nil || (named \x26\x26 r.Definition.isBlank())", "return named \x26\x26 r.Definition.isBlank()")' $app -run '^TestAChoiceCannotReachAStepATriggerAnAccountOrAScopeThroughTheApi$'
mutate "a template named alone is made as a rule with no definition" internal/automation/template_create.go \
  's.replace("return r.Choices != nil || (named \x26\x26 r.Definition.isBlank())", "return r.Choices != nil || (named \x26\x26 false)")' $app -run '^TestAChoiceLeftOutIsAProblemOfTheRuleAndTheRuleStaysOff$'
mutate "the migration turns the parts on where people already are" internal/db/migrations/0118_experimental_automation_for_new_installations.sql \
  's.replace("AND NOT EXISTS (SELECT 1 FROM users)", "AND true")' $app -run '^TestAnUpgradedInstallationWithPeopleAndNothingOnStaysAsItIs$'
mutate "the migration overwrites what an administrator chose" internal/db/migrations/0118_experimental_automation_for_new_installations.sql \
  's.replace("AND value = jsonb_build_object(\x27on\x27, \x27[]\x27::jsonb)", "AND true")' $app -run '^TestTheMigrationLeavesAListThatIsNotEmptyAloneEvenBeforeAnyoneIsThere$'
mutate_web "a word of the search may sit in the middle of a word" src/views/automation/templates-model.ts \
  's.replace("candidate.startsWith(word)", "candidate.includes(word)")' src/views/automation/templates-model.test.ts
mutate_web "the tool filter keeps every template" src/views/automation/templates-model.ts \
  's.replace("(!filter.tool || template.tools.includes(filter.tool))", "true")' src/views/automation/templates-model.test.ts
mutate "the audit entry of a rule does not say its template" internal/automation/service.go \
  's.replace("\t\tdetails[\"from_template\"] = r.FromTemplate\n", "")' $app -run '^TestTheAuditLogNamesTheTemplateARuleCameFrom$'
mutate "a label choice is kept as it was typed" internal/automation/template_build.go \
  's.replace("label, err := labels.Clean(text)", "_ = labels.Clean\n\tlabel, err := text, error(nil)")' ./internal/automation/ -run '^(TestALabelChoiceIsWrittenAsAPageWritesALabel|TestALabelThatAPageCannotHaveIsRefusedWhenTheRuleIsMade)$'
mutate "a template that needs a capability is built without it" internal/automation/template_build.go \
  's.replace("if !have.has(tpl.Needs) {", "if false {")' ./internal/automation/ -run '^TestATemplateThatNeedsACapabilityIsRefusedAndNotListedWithoutIt$'
mutate "a template that needs a capability is listed without it" internal/automation/templates.go \
  's.replace(" \x26\x26 have.has(t.Needs) {", " {")' ./internal/automation/ -run '^TestATemplateThatNeedsACapabilityIsRefusedAndNotListedWithoutIt$'
mutate "an installation that has nothing has every capability" internal/automation/templates.go \
  's.replace("return need == \"\" || (c != nil \x26\x26 c(need))", "return true")' ./internal/automation/ -run '^TestATemplateThatNeedsACapabilityIsRefusedAndNotListedWithoutIt$'
mutate "a rule from a template may bring a reason to take it over" internal/automation/template_create.go \
  's.replace(" || asked.TakeOverReason != \"\" {", " {")' ./internal/automation/ -run '^TestARequestForATemplateThatBringsAnythingMoreIsRefused$'
mutate "a rule from a template may bring a format" internal/automation/template_create.go \
  's.replace(" || asked.Format != 0", "")' ./internal/automation/ -run '^TestARequestForATemplateThatBringsAnythingMoreIsRefused$'
mutate "the name of a choice that is refused keeps a control character" internal/automation/template_build.go \
  's.replace("r \x3c \x27 \x27 || ", "")' ./internal/automation/ -run '^TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText$'
mutate "the name of a choice that is refused keeps a delete character" internal/automation/template_build.go \
  's.replace(" || r == 0x7f", "")' ./internal/automation/ -run '^TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText$'
mutate "the name of a choice that is refused keeps a broken character" internal/automation/template_build.go \
  's.replace("r == utf8.RuneError || ", "")' ./internal/automation/ -run '^TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText$'
mutate "the name of a choice that is refused is cut one character late" internal/automation/template_build.go \
  's.replace("[]rune(out)[:40]", "[]rune(out)[:41]")' ./internal/automation/ -run '^TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText$'
mutate "the name of a choice that is refused is cut too late" internal/automation/template_build.go \
  's.replace("utf8.RuneCountInString(out) \x3e 40", "utf8.RuneCountInString(out) \x3e 41")' ./internal/automation/ -run '^TestAnUnknownNameInARefusalIsShownWithoutWhatIsNotText$'
mutate "a days choice may be written with a plus sign" internal/automation/template_build.go \
  's.replace(" || raw[0] == \x27+\x27", "")' ./internal/automation/ -run '^TestADaysChoiceIsOnlyDigits$'
mutate "a rule the editor only named is said to be built from the template" internal/automation/service.go \
  's.replace("builtFromTemplate: in.builtFromTemplate", "builtFromTemplate: true")' $app -run '^TestOnlyARuleTheServerBuiltFromATemplateIsSaidToBeBuiltFromIt$'
mutate "a rule built from a template is not said to be" internal/automation/template_create.go \
  's.replace("builtFromTemplate: true,", "builtFromTemplate: false,")' $app -run '^TestOnlyARuleTheServerBuiltFromATemplateIsSaidToBeBuiltFromIt$'
mutate "a key that names no template is kept on a rule" internal/automation/details.go \
  's.replace("if _, known := templateByKey(key); !known {", "if false {")' $app -run '^TestOnlyARuleTheServerBuiltFromATemplateIsSaidToBeBuiltFromIt$'

# Wave FX24: the text of a failed request is made safe for a line of the log (CodeQL go/log-injection).
mutate "a failed request logs the text of its error as it is" internal/httpapi/server.go \
  's.replace("\"error\", logText(fmt.Sprint(err)),", "\"error\", fmt.Sprint(err),")' ./internal/httpapi/ -run '^TestALineBreakInTheTextOfAnErrorCannotStartAForgedLogLine$'
mutate "a line break in the text of an error stays a line break" internal/httpapi/logtext.go \
  's.replace("return strings.ReplaceAll(strings.ReplaceAll(text, \"\\n\", `\\n`), \"\\r\", `\\r`)", "return text")' ./internal/httpapi/ -run '^TestALineBreakInTheTextOfAnErrorCannotStartAForgedLogLine$'
mutate "other control characters stay in the text of an error" internal/httpapi/logtext.go \
  's.replace("unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)", "unicode.In(r, unicode.Zl, unicode.Zp)")' ./internal/httpapi/ -run '^TestALineBreakInTheTextOfAnErrorCannotStartAForgedLogLine$'
mutate "the separators of lines stay in the text of an error" internal/httpapi/logtext.go \
  's.replace("unicode.In(r, unicode.Cc, unicode.Zl, unicode.Zp)", "unicode.In(r, unicode.Cc)")' ./internal/httpapi/ -run '^TestALineBreakInTheTextOfAnErrorCannotStartAForgedLogLine$'

# Spec 129, wave TK2: one table of scope classes, granular scopes inside exactly one classic scope,
# and a credential reaches what its person may, its scopes hold and its spaces allow.
mutate "writing and deleting swap their classic scopes" internal/identity/scope_catalogue.go \
  's.replace("ActionWrite: ScopeContentWrite,\n\tActionDelete: ScopeContentDelete,", "ActionWrite: ScopeContentDelete,\n\tActionDelete: ScopeContentWrite,")' ./internal/identity/ -run '^TestEveryGranularScopeLiesInsideExactlyOneClassicScope$'
mutate "the audit log and the system swap their classic scopes" internal/identity/scope_catalogue.go \
  's.replace("{\"admin.audit\": ScopeAdminAudit, \"admin.system\": ScopeAdminSystem}", "{\"admin.audit\": ScopeAdminSystem, \"admin.system\": ScopeAdminAudit}")' ./internal/identity/ -run '^TestEveryGranularScopeLiesInsideExactlyOneClassicScope$'
mutate "reading the users lies inside admin:system" internal/identity/scope_catalogue.go \
  's.replace("{\"admin.audit\": ScopeAdminAudit, ", "{\"admin.users\": ScopeAdminSystem, \"admin.audit\": ScopeAdminAudit, ")' ./internal/identity/ -run '^(TestEveryGranularScopeLiesInsideExactlyOneClassicScope|TestEveryClassicScopeHoldsExactlyItsChildren)$'
mutate "a classic scope without children starts" internal/identity/scope_catalogue.go \
  's.replace("\t\tif entry.children.IsEmpty() {\n", "\t\tif false \x26\x26 entry.children.IsEmpty() {\n")' ./internal/identity/ -run '^TestACatalogueWithAChildlessClassicScopeDoesNotStart$'
mutate "a granular scope holds its whole classic scope" internal/identity/scope_catalogue.go \
  's.replace("\t\t\tout.add(i)\n", "\t\t\tout = out.union(c.classic[c.granular[i].parent].children)\n")' ./internal/identity/ -run '^TestAGranularScopeHoldsOnlyItself$'
mutate "one child is enough to hold a classic scope" internal/identity/scope_catalogue.go \
  's.replace("return s.bits[0]\x26o.bits[0] == o.bits[0] \x26\x26 s.bits[1]\x26o.bits[1] == o.bits[1]", "return s.bits[0]\x26o.bits[0] != 0 || s.bits[1]\x26o.bits[1] != 0")' ./internal/identity/ -run '^TestHoldingAClassicScopeIsHoldingEachOfItsChildren$'
mutate "a name the catalogue does not know is held" internal/identity/scope_catalogue.go \
  's.replace("\t\treturn s.holdsAll(entry.children)\n\t}\n\treturn false\n", "\t\treturn s.holdsAll(entry.children)\n\t}\n\treturn true\n")' ./internal/identity/ -run '^TestAnUnknownNameIsNeverInASet$'
mutate "sharing is not risky" internal/identity/scope_catalogue.go \
  's.replace("\t\tc = ClassChanges | ClassRisky | ClassOutward\n", "\t\tc = ClassChanges | ClassOutward\n")' $httpapi -run '^(TestAnAssistantDeletesOrSharesAtMost20TimesAMinute|TestOnlyScopesThatDeleteShareOrChangeAccessCountAsRisky)$'
mutate "a scope of Administration is not one" internal/identity/scope_catalogue.go \
  's.replace("\tif family == familyAdministration {\n\t\tc |= ClassAdministration", "\tif false {\n\t\tc |= ClassAdministration")' ./internal/identity/ -run '^(TestTheClassicScopesKeepTheClassesTheGuardsGaveThem|TestAGranularScopeHasTheClassesOfItsParent)$'
mutate "a new token takes the audit log scope nobody may choose" internal/identity/tokens.go \
  's.replace("\tgranular := ChoosableGranularScopes()\n", "\tgranular := append(ChoosableGranularScopes(), \"admin.audit:read\")\n")' ./internal/identity/ -run '^TestANewTokenRefusesAnUnknownOrUnchoosableScope$'
mutate "the note of the old write ignores what the token holds besides" internal/identity/scopes.go \
  's.replace("\treturn !GrantedScopes(besides).Contains(scope)\n", "\treturn len(besides) >= 0\n")' ./internal/identity/ -run '^TestOnlyTheOldWriteSetsOldWrite$'
mutate "a token holds content:write beside what it stores" internal/identity/tokens.go \
  's.replace("p.granted = true, id, ExpandScopes(p.storedScopes), GrantedScopes(p.storedScopes)", "p.granted = true, id, ExpandScopes(p.storedScopes), GrantedScopes(append(p.storedScopes, ScopeContentWrite))")' $app -run '^(TestATokenReachesOnlyWhatItsScopesAndSpacesAllow|TestAGranularTokenAddsACommentButMayNotEditThePage)$'
mutate "the scope check of a token takes the classic scope" internal/httpapi/credentials.go \
  's.replace("if a.scope != identity.ScopeAny \x26\x26 !p.Holds(a.scope) {", "if a.scope != identity.ScopeAny \x26\x26 !p.Holds(identity.ClassicScopeOf(a.scope)) {")' $app -run '^(TestAGranularTokenAddsACommentButMayNotEditThePage|TestATokenReachesOnlyWhatItsScopesAndSpacesAllow)$'
mutate "the challenge names the classic scope" internal/httpapi/credentials.go \
  's.replace("+strings.Join(refusal.named, \" \")+", "+classic+")' $app -run '^TestARefusalForAMissingScopeNamesTheGranularScopeAndTheClassicOne$'
mutate "a read-only instance keeps the scopes that change" internal/httpapi/credentials.go \
  's.replace("\t\treturn changes(scope) || identity.ScopeIs(scope, identity.ClassExports)\n", "\t\treturn identity.ScopeIs(scope, identity.ClassExports)\n")' $httpapi -run '^TestAReadOnlyInstanceLeavesOnlyWhatNeitherChangesNorExports$'
mutate "a route asks by its granular scope" internal/httpapi/router.go \
  's.replace("\ta.ask = asks(pattern, a.ClassicScope())\n", "\ta.ask = asks(pattern, a.scope)\n")' $httpapi -run '^TestAChangeOfAdministrationStillAsksWithAGranularScope$'
mutate "a route with a classic scope starts" internal/httpapi/router.go \
  's.replace("scope != identity.ScopeAny \x26\x26 !identity.IsGranularScope(scope) {", "scope != identity.ScopeAny \x26\x26 false {")' $httpapi -run '^TestARouteWithAClassicScopeDoesNotStart$'
mutate "the classic filter lists tokens that hold granular scopes" internal/identity/token_list.go \
  's.replace("($11 = \x27classic\x27 AND NOT t.scopes \x26\x26 $12::text[])", "($11 = \x27classic\x27 AND t.scopes \x26\x26 $12::text[])")' $app -run '^TestTheAdministrationListFiltersTokensByStyle$'
mutate "the granular filter lists mixed tokens" internal/identity/token_list.go \
  's.replace("t.scopes \x26\x26 $12::text[] AND NOT t.scopes \x26\x26 $13::text[])", "t.scopes \x26\x26 $12::text[])")' $app -run '^TestTheAdministrationListFiltersTokensByStyle$'
mutate "a granular scope of Administration passes a space limit" internal/identity/scope_catalogue.go \
  's.replace("\tif family == familyAdministration {\n\t\tc |= ClassAdministration", "\tif false {\n\t\tc |= ClassAdministration")' $app -run '^TestAStoredGranularScopeOfAdministrationNeverPassesASpaceLimit$'
mutate "deleting a comment moves to page:delete" internal/httpapi/scopes.go \
  's.replace(/("DELETE \/api\/v1\/comments\/\{id\}":\s+)"comment:delete"/, "$1\"page:delete\"")' $httpapi -run '^TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames$'
mutate "changing who is an administrator needs only the users scope" internal/httpapi/scopes.go \
  's.replace(/("PUT \/api\/v1\/admin\/users\/\{id\}\/permissions":\s+)"admin\.permissions:write"/, "$1\"admin.users:write\"")' $httpapi -run '^(TestChangingAGlobalPermissionNeedsThePermissionsScope|TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames)$'
mutate "the rule templates move to the page templates" internal/httpapi/scopes.go \
  's.replace(/("GET \/api\/v1\/rule-templates":\s+)"automation:read"/, "$1\"template:read\"")' $httpapi -run '^TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames$'
mutate "the decisions on proposals move to page:read" internal/httpapi/scopes.go \
  's.replace(/("POST \/api\/v1\/pages\/\{id\}\/proposals\/decisions":\s+)"page:write"/, "$1\"page:read\"")' $httpapi -run '^TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames$'
mutate "a connection holds content:write beside what it was granted" internal/identity/tokens.go \
  's.replace("granted: GrantedScopes(stored),", "granted: GrantedScopes(append(stored, ScopeContentWrite)),")' $app -run '^TestAConnectionThatChangesSomethingStillNeedsTheScopeOfTheRoute$'
mutate "a read-only instance leaves an assistant its exports" internal/httpapi/credentials.go \
  's.replace("\tcase mode == settings.AssistantsReadOnly \x26\x26 identity.ScopeIs(scope, identity.ClassExports):\n", "\tcase false:\n")' $app -run '^TestAReadOnlyInstanceRefusesAnAssistantEveryExport$'
mutate "describe_api offers a route only by its granular scope" internal/mcp/catalogue_api.go \
  's.replace(" || slices.Contains(held, r.ClassicScope)", "")' $app -run '^TestDescribeAPIListsTheRoutesEitherStyleOfATokenReaches$'
# Wave CI2a: the read of a Confluence Cloud site (spec 125). The download redirect goes to one host,
# once, without a credential; the token is sealed for one run and wiped at the end; the pace obeys the site.
mutate "a download redirect goes to any host" internal/outward/stream.go \
  's.replace("err != nil || host != f.downloadHost {", "err != nil || host == \"\\x00\" {")' ./internal/outward/ -run '^TestARedirectToAnyOtherHostIsRefused$'
mutate "a download redirect may use plain http" internal/outward/stream.go \
  's.replace("u.Scheme != \"https\" || u.User != nil", "u.User != nil")' ./internal/outward/ -run '^TestARedirectToAnyOtherHostIsRefused$'
mutate "a download redirect may name another port" internal/outward/stream.go \
  's.replace("port != \"\" \x26\x26 port != httpsPort", "port == \"\\x00\"")' ./internal/outward/ -run '^TestARedirectToAnyOtherHostIsRefused$'
mutate "a call that follows no redirect follows one" internal/outward/stream.go \
  's.replace("if rule != DownloadHostOnly {", "if false {")' ./internal/outward/ -run '^TestARedirectIsRefusedByACallThatAllowsNone$'
mutate "a download redirect carries the credential" internal/outward/stream.go \
  's.replace("f.send(ctx, target, \"\")", "f.send(ctx, target, first.Request.Header.Get(\"Authorization\"))")' ./internal/outward/ -run '^TestTheRedirectCarriesNoCredentials$'
mutate "a second download redirect is followed" internal/outward/stream.go \
  's.replace("if isRedirect(second.StatusCode) {", "if false {")' ./internal/outward/ -run '^TestASecondRedirectIsRefused$'
mutate "a page of a list follows a link without its cursor" internal/confluenceapi/client.go \
  's.replace("return \"\", errors.New(\"confluenceapi: a next page without a cursor\")", "return \"\", nil")' ./internal/confluenceapi/ -run '^TestANextLinkWithoutACursorIsNotFollowed$'
mutate "a Retry-After of the site is not obeyed" internal/confluenceapi/client.go \
  's.replace("wait, said := retryAfter(a.header.Get(\"Retry-After\"), c.clock.Now())", "wait, said := time.Duration(0), false")' ./internal/confluenceapi/ -run '^(TestARetryAfterIsObeyedExactlyAndNeverFails|TestARetryAfterAsADateIsObeyed)$'
mutate "a wait without a Retry-After has no ceiling" internal/confluenceapi/client.go \
  's.replace("wait = min(firstPause<<min(n, 10), longestPause)", "wait = firstPause << min(n, 10)")' ./internal/confluenceapi/ -run '^TestA429WithoutRetryAfterWaitsThirtySecondsThenDoublesToTenMinutes$'
mutate "a refusal on an item is never a missing scope" internal/confluenceapi/client.go \
  's.replace("if !call.Item || c.denied[call.Kind] >= deniedInARow {", "if !call.Item {")' ./internal/confluenceapi/ -run '^TestFiveRefusals403InARowOfOneKindOfCallAreAMissingScope$'
mutate "a 404 on the first calls is a site that was not found" internal/confluenceapi/client.go \
  's.replace("if call.First {", "if false {")' ./internal/confluenceapi/ -run '^TestA404OnTheFirstCallsSaysTheTokenWasNotAcceptedAndIsNotRetried$'
mutate "a token with scopes on the address of a site is a token refused" internal/confluenceapi/client.go \
  's.replace("case !c.viaGateway \x26\x26 strings.HasPrefix(", "case false \x26\x26 strings.HasPrefix(")' ./internal/confluenceapi/ -run '^TestAScopedTokenSentToTheAddressOfASiteIsToldToUseTheGateway$'
mutate "a 401 of the gateway that says OAuth is a token to send to the gateway" internal/confluenceapi/client.go \
  's.replace("case !c.viaGateway \x26\x26 strings.HasPrefix(", "case strings.HasPrefix(")' ./internal/confluenceapi/ -run '^TestThe401OfTheGatewayThatSaysOAuthIsATokenThatWasRefused$'
mutate "a failed scope check is a token refused" internal/confluenceapi/client.go \
  's.replace("case a.header.Get(\"X-Failure-Category\") == scopeCheckCategory:", "case false:")' ./internal/confluenceapi/ -run '^TestAFailedScopeCheckSaysTheTokenLacksAScopeAndListsThemAll$'
mutate "a token with classic scopes is told nothing of granular scopes" internal/exchange/confluence_connect.go \
  's.replace("e.Class == confluenceapi.ClassScope \x26\x26 e.ScopeCheck {", "false {")' $app -run '^TestATokenWithClassicScopesIsToldToMakeOneWithGranularScopes$'
mutate "a failure of the site is not tried again" internal/confluenceapi/client.go \
  's.replace("if attempt < transientRetries {", "if false {")' ./internal/confluenceapi/ -run '^TestAServerFailureThatPassesIsRetriedWithBackoff$'
mutate "failures in a row never stop the run" internal/confluenceapi/client.go \
  's.replace("tooMany := c.failed >= failuresInARow", "tooMany := false")' ./internal/confluenceapi/ -run '^TestTenFailuresInARowStopTheRunAndASuccessStartsTheCountAgain$'
mutate "a good answer does not start the count of failures again" internal/confluenceapi/client.go \
  's.replace("c.failed, c.pauses, c.denied[call.Kind] = 0, 0, 0", "c.pauses = 0")' ./internal/confluenceapi/ -run '^(TestTenFailuresInARowStopTheRunAndASuccessStartsTheCountAgain|TestASuccessBetweenRefusalsStartsTheCountAgain)$'
mutate "calls are not spaced by the pace" internal/confluenceapi/pace.go \
  's.replace("p.next = start.Add(gap)", "p.next = start")' ./internal/confluenceapi/ -run '^TestCallsAreSpacedSoThePaceNeverPassesTheSetting$'
mutate "near the limit the pace is not halved" internal/confluenceapi/pace.go \
  's.replace("gap *= 2", "gap *= 1")' ./internal/confluenceapi/ -run '^TestNearTheLimitHalvesThePaceUntilTheReset$'
mutate "more calls are in flight than the limit" internal/confluenceapi/pace.go \
  's.replace("maxInFlight = 2", "maxInFlight = 20")' ./internal/confluenceapi/ -run '^(TestNoMoreCallsAreInFlightThanTheLimit|TestAClientNeverHasMoreThanTwoCallsOnTheirWay)$'
mutate "a sealed token opens for any run" internal/exchange/confluence_credential.go \
  's.replace("\"import-connection:\" + run.String() + \":\" + owner.String()", "\"import-connection:\" + owner.String()")' ./internal/exchange/ -run '^TestACredentialSealedForOneRunOwnerAndSiteDoesNotOpenForAnother$'
mutate "the end of a read keeps the token" internal/exchange/import.go \
  's.replace("wipeCredential(ctx, tx, run.ID); err != nil {\n\t\treturn false, err", "error(nil); err != nil {\n\t\treturn false, err")' $app -run '^(TestATokenIsNeverKeptInTheClearAnywhereAfterASiteIsRead|TestAReadThatTheSiteRefusesEndsFailedAndWipesTheToken)$'
mutate "a read that stopped too often keeps the token" internal/exchange/confluence_connect.go \
  's.replace("return run, true, wipeCredential(ctx, tx, id)", "return run, true, nil")' $app -run '^TestAReadThatAStoppedWorkerLeftGoesOnAndFailsAfterThreeTries$'
mutate "a read of a site is settled as a read of a file" internal/exchange/exchange.go \
  's.replace("s.settleSiteImportRead)", "s.settleRead)")' $app -run '^TestAReadThatAStoppedWorkerLeftGoesOnFromWhereItWas$'
mutate "a read of a file is settled as a read of a site" internal/exchange/exchange.go \
  's.replace("jb.OnInterrupted(JobKindImportRead, s.settleRead)", "jb.OnInterrupted(JobKindImportRead, s.settleSiteRead)")' $app -run '^TestAReadAStoppedWorkerLeftIsSettled$'
mutate "a job that does not own the run settles it" internal/exchange/confluence_connect.go \
  's.replace("WHERE id = $1 AND source = $2 AND state = $3 AND `+ownedBy(\"$4\"),", "WHERE id = $1 AND source = $2 AND state = $3 AND $4::uuid IS NOT NULL`,")' $app -run '^TestAJobThatDoesNotOwnTheRunOfASiteLeavesItAlone$'
mutate "an interrupted count of a site read stays reading" internal/exchange/confluence_connect.go \
  's.replace("if counting {", "if counting \x26\x26 false {")' $app -run '^TestAnInterruptedCountOfASiteReadGoesBackToItsReport$'
mutate "a cancelled count of a site read ends the run" internal/exchange/confluence_connect.go \
  's.replace("if counting {\n\t\treturn s.settleRead(ctx, tx, j)\n\t}\n\t_, _, err", "if counting \x26\x26 false {\n\t\treturn s.settleRead(ctx, tx, j)\n\t}\n\t_, _, err")' $app -run '^TestACancelledCountOfASiteReadKeepsItsReport$'
mutate "a job that lost the run writes the progress of a site read" internal/exchange/confluence_site_read.go \
  's.replace("err = r.whileOwned(ctx, func(", "err = pgx.BeginFunc(ctx, r.s.pool, func(")' $app -run '^TestAJobThatLostTheRunOfASiteWritesNoProgress$'
mutate "a job that lost the run of a site goes on after its progress" internal/exchange/confluence_site_read.go \
  's.replace("if errors.Is(err, errNotOwned) {", "if errors.Is(err, errNotOwned) \x26\x26 false {")' $app -run '^TestAJobThatLostTheRunOfASiteWritesNoProgress$'
mutate "a job that lost the run writes the snapshot of a site read" internal/exchange/confluence_site_read.go \
  's.replace("if err := r.whileOwned(ctx, write); err != nil {", "if err := write(nil); err != nil {")' $app -run '^TestAJobThatLostTheRunOfASiteWritesNoSnapshot$'
mutate "a hand-over of a site read whose claim was taken over queues a job" internal/exchange/confluence_site_read.go \
  's.replace("if !held {", "if !held \x26\x26 false {")' $app -run '^TestAHandOverOfASiteReadWhoseClaimWasTakenOverQueuesNothing$'
mutate "a hand-over of a site read takes the run from another job" internal/exchange/confluence_site_read.go \
  's.replace("ownedBy(\"$4\"),", "\"$4::uuid IS NOT NULL\",")' $app -run '^TestAHandOverOfASiteReadAfterAnotherJobTookTheRunQueuesNothing$'
mutate "a site read names no job at its start" internal/exchange/confluence_connect.go \
  's.replace("run.SourceSiteAddress, run.JobID)", "run.SourceSiteAddress, nil)")' $app -run '^TestARunOfASiteNamesTheJobThatReadsIt$'
mutate "a site read that goes on names no job" internal/exchange/confluence_connect.go \
  's.replace("runID, next)", "runID, []any{next, nil}[1])")' $app -run '^TestARunOfASiteNamesTheJobThatReadsIt$'
mutate "a job that lost the run of a site fails" internal/exchange/confluence_connect.go \
  's.replace("errors.Is(err, errSiteRemoved), errors.Is(err, errNotOwned):", "errors.Is(err, errSiteRemoved):")' $app -run '^TestAJobThatLostTheRunOfASiteWritesNoProgress$'
mutate "a removed connection queues no removal of the snapshot" internal/exchange/confluence_connect.go \
  's.replace("if run.objectKey != \"\" {\n\t\tif err := storage.QueueDeletion", "if run.objectKey == \"-\" {\n\t\tif err := storage.QueueDeletion")' $app -run '^TestRemovingAConnectionQueuesTheRemovalOfTheSnapshot$'
mutate "a removed connection leaves the run pointing at its snapshot" internal/exchange/confluence_connect.go \
  's.replace("finished_at = now(), object_key = \x27\x27, people_map", "finished_at = now(), people_map")' $app -run '^TestRemovingAConnectionQueuesTheRemovalOfTheSnapshot$'
mutate "a removed connection keeps the choices of who people are" internal/exchange/confluence_connect.go \
  's.replace("people_map = \x27{}\x27,\n\t\treport", "report")' $app -run '^TestRemovingAConnectionForgetsWhoTheAccountsWere$'
mutate "a removed connection keeps who the accounts were" internal/exchange/confluence_connect.go \
  's.replace("(report #- \x27{confluence,accounts}\x27 #- \x27{confluence,groups}\x27)", "report")' $app -run '^TestRemovingAConnectionForgetsWhoTheAccountsWere$'
mutate "a read put back is not the job of its run" internal/exchange/confluence_connect.go \
  's.replace("in.RunID, j.ID)\n\treturn err", "in.RunID, nil)\n\treturn err")' $app -run '^TestAReadPutBackIsTheJobTheRunNames$'
mutate "a failed start gives up the lock before it takes its snapshot away" internal/exchange/confluence_connect.go \
  's.replace("err = pgx.BeginFunc(start, tx, func(tx pgx.Tx) error { return s.queueSiteRead(start, tx, c, \x26run) })", "err = s.queueSiteRead(start, tx, c, \x26run)")' $app -run '^TestAFailedStartTakesItsSnapshotAwayWhileItHoldsTheLock$'
mutate "a failed start leaves its snapshot" internal/exchange/confluence_connect.go \
  's.replace("\t\t\ts.removeUpload(start, run)\n", "")' $app -run '^TestAFailedStartTakesItsSnapshotAwayWhileItHoldsTheLock$'
mutate "a client that goes away cuts the start of a read short" internal/exchange/confluence_connect.go \
  's.replace("context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)", "context.WithTimeout(ctx, finishTimeout)")' $app -run '^TestAStartWhoseClientWentAwayLeavesNoSnapshotWithoutARun$'
mutate "a site read is a job of the kind of a file" internal/exchange/confluence_connect.go \
  's.replace("s.jobs.Enqueue(ctx, tx, JobKindSiteRead,", "s.jobs.Enqueue(ctx, tx, JobKindImportRead,")' $app -run '^TestAReadOfASiteAndItsCountAreJobsOfAKindOfTheirOwn$'
mutate "a count of a site read is a job of the kind of a file" internal/exchange/confluence_recount.go \
  's.replace("return JobKindSiteRead", "return JobKindImportRead")' $app -run '^TestAReadOfASiteAndItsCountAreJobsOfAKindOfTheirOwn$'
mutate "the clean-up takes a site read whose job waits" internal/exchange/import.go \
  's.replace("[]string{JobKindImportRead, JobKindSiteRead}", "[]string{JobKindImportRead}")' $app -run '^TestTheCleanUpLeavesAnOldReadOfASiteWhoseJobWaits$'
mutate "a stop of the worker during the report ends a site read" internal/exchange/confluence.go \
  's.replace("\x26\x26 ctx.Err() != nil {", "\x26\x26 ctx.Err() != nil \x26\x26 false {")' $app -run '^TestAWorkerThatStopsWhileTheReportIsMadeKeepsTheReadOfASite$'
mutate "a report is made from a snapshot that is not done" internal/exchange/confluence_site_state.go \
  's.replace(" || st.Phase != phaseDone {", " {")' $app -run '^TestAReportIsNotMadeFromASnapshotThatIsNotDone$'
mutate "a job that lost the run of a site calls it again" internal/exchange/confluence_site_read.go \
  's.replace("if !owns {\n\t\treturn errNotOwned", "if !owns \x26\x26 false {\n\t\treturn errNotOwned")' $app -run '^TestAJobThatLostTheRunOfASiteSendsNoFurtherCall$'
mutate "the rest of a site read is handed to a job of the kind of a file" internal/exchange/confluence_site_read.go \
  's.replace("r.s.jobs.Enqueue(ctx, tx, JobKindSiteRead,", "r.s.jobs.Enqueue(ctx, tx, JobKindImportRead,")' $app -run '^TestAHandOverOfASiteReadQueuesAJobOfTheKindOfASite$'
mutate "a site read that goes on after a stop is a job of the kind of a file" internal/exchange/confluence_connect.go \
  's.replace("s.jobs.EnqueueIn(ctx, tx, JobKindSiteRead,", "s.jobs.EnqueueIn(ctx, tx, JobKindImportRead,")' $app -run '^TestARunOfASiteNamesTheJobThatReadsIt$'
mutate "a hand-over after the end of a list reads the list again" internal/exchange/confluence_site_read.go \
  's.replace("if cursor == \"\" {\n", "if cursor == \"-\" {\n")' $app -run '^TestAHandOverOfASiteReadQueuesAJobOfTheKindOfASite$'
mutate "a connection wiped without a run leaves its snapshot" internal/exchange/confluence_connect.go \
  's.replace("if !hasRun {", "if !hasRun \x26\x26 false {")' $app -run '^TestWipingAConnectionWithoutARunQueuesTheRemovalOfItsSnapshot$'
mutate "a connection removed without a run leaves its snapshot" internal/exchange/confluence_connect.go \
  's.replace("if err := queueRunlessSnapshot(ctx, tx, id); err != nil {\n\t\t\treturn err\n\t\t}\n", "")' $app -run '^TestRemovingAConnectionWithoutARunQueuesTheRemovalOfItsSnapshot$'
mutate "a half read page is kept when it is read again" internal/exchange/confluence_site_read.go \
  's.replace("\trec.Comments, rec.Files, rec.Labels, rec.Properties = nil, nil, nil, nil\n", "")' $app -run '^TestAPageReadAgainAfterAStopIsCountedOnce$'
mutate "what a half read page counted is counted again" internal/exchange/confluence_site_read.go \
  's.replace("r.st.Counts.restorePages(*r.beforePage)", "r.st.Counts.restorePages(r.st.Counts.ofPages())")' $app -run '^TestAPageReadAgainAfterAStopIsCountedOnce$'
mutate "a parent asked for is asked for again after a stop" internal/exchange/confluence_site_read.go \
  's.replace("\t\tr.st.Tried[rec.Parent] = true\n", "")' $app -run '^TestAParentThatCouldNotBeReadIsNotAskedForAgainAfterAStop$'
mutate "a streaming call skips the check of its address" internal/outward/stream.go \
  's.replace("to, err := s.check(ctx, req.URL)", "u, err := s.parseTarget(req.URL)\n\tto := checkedAddress{u}")' ./internal/outward/ -run '^TestAGetForAHostThatIsNotListedMakesNoRequest$'
mutate "an address that was never checked is called" internal/outward/stream.go \
  's.replace("if u == nil {", "if u == nil \x26\x26 false {")' ./internal/outward/ -run '^TestTheZeroCheckedAddressIsNeverCalled$'
mutate "a download redirect may name a person" internal/outward/stream.go \
  's.replace(" || u.User != nil", "")' ./internal/outward/ -run '^TestARedirectToAnyOtherHostIsRefused$'
mutate "a call goes through the proxy of the environment" internal/outward/outward.go \
  's.replace("Proxy:             nil,", "Proxy:             http.ProxyFromEnvironment,")' ./internal/outward/ -run '^TestNoOutgoingCallUsesAProxy$'
mutate "a call may go over plain http" internal/outward/outward.go \
  's.replace("u.Scheme != \"https\" \x26\x26 !(s.options.AllowPrivate \x26\x26 u.Scheme == \"http\")", "u.Scheme != \"https\" \x26\x26 u.Scheme != \"http\"")' ./internal/outward/ -run '^TestAnAddressOnAnotherPortOrOverPlainHTTPIsRefused$'
mutate "a call may go to another port" internal/outward/outward.go \
  's.replace("port != \"\" \x26\x26 port != \"443\" \x26\x26 !s.options.AllowPrivate", "port == \"\\x00\"")' ./internal/outward/ -run '^TestAnAddressOnAnotherPortOrOverPlainHTTPIsRefused$'
mutate "a host that only ends like a site is one" internal/exchange/confluence_connect.go \
  's.replace("strings.HasSuffix(host, siteHostSuffix)", "strings.HasSuffix(host, siteHostSuffix[1:])")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'
mutate "a host that only holds the name of a site is one" internal/exchange/confluence_connect.go \
  's.replace("strings.HasSuffix(host, siteHostSuffix)", "strings.Contains(host, siteHostSuffix)")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'
mutate "a site without a name is one" internal/exchange/confluence_connect.go \
  's.replace(" \x26\x26 len(host) > len(siteHostSuffix)", "")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'
mutate "a site is read on another port" internal/exchange/confluence_connect.go \
  's.replace("case port != \"\" || !isASCII(host)", "case !isASCII(host)")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'
mutate "a site is at any path" internal/exchange/confluence_connect.go \
  's.replace("(path == \"\" || path == \"/wiki\")", "path != \"\\x00\"")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'
mutate "an address with a zone is a site" internal/exchange/confluence_connect.go \
  's.replace(" || strings.ContainsAny(host, \":%\")", "")' ./internal/exchange/ -run '^TestAnAddressThatIsNoSiteOfTheCloudProductIsRefused$'

mutate "a read taken up again without a limit" internal/exchange/confluence_connect.go \
  's.replace("maxResumes = 3", "maxResumes = 300")' $app -run '^TestAReadThatAStoppedWorkerLeftGoesOnAndFailsAfterThreeTries$'
mutate "a token that no run took up is never wiped" internal/exchange/confluence_connect.go \
  's.replace("c.created_at < now() - $2::interval", "c.created_at < now() + $2::interval")' $app -run '^TestAConnectionThatNoRunTookUpIsWipedAfterADay$'
mutate "anyone connects to a site" internal/exchange/confluence_connect.go \
  's.replace("if err := s.requireAdministrator(ctx, c); err != nil {", "if err := error(nil); err != nil {")' $app -run '^TestTheServiceRefusesAnyoneButAnAdministratorWhateverTheRoute$'
mutate "a removed connection leaves its token" internal/exchange/confluence_connect.go \
  's.replace("DELETE FROM import_connections WHERE id = $1 RETURNING created_by", "UPDATE import_connections SET resumes = resumes WHERE id = $1 RETURNING created_by")' $app -run '^TestAReadWhoseConnectionIsRemovedEndsAndWipesTheToken$'
# Wave CI2a, after review: the limits of a read, who opens a token, and what a cancel or a retry does.
mutate "a sealed token opens for any owner" internal/exchange/confluence_credential.go \
  's.replace("run.String() + \":\" + owner.String() + \":\" + site", "run.String() + \":\" + site")' ./internal/exchange/ -run '^TestACredentialSealedForOneRunOwnerAndSiteDoesNotOpenForAnother$'
mutate "a sealed token opens for any site" internal/exchange/confluence_credential.go \
  's.replace("owner.String() + \":\" + site", "owner.String()")' ./internal/exchange/ -run '^TestACredentialSealedForOneRunOwnerAndSiteDoesNotOpenForAnother$'
mutate "the change of key names a token for no site" internal/exchange/confluence_credential.go \
  's.replace("return ConnectionSealContext(run, owner, parts[2]), nil", "return ConnectionSealContext(run, owner, \"\"), nil")' $app -run '^TestResealReachesTheTokenOfASiteRead$'
mutate "a connection opens for anyone who asks" internal/exchange/confluence_connect.go \
  's.replace("err == nil \x26\x26 (stored.owner != c.UserID || stored.expired(s.now()))", "err == nil \x26\x26 (stored.expired(s.now()))")' $app -run '^(TestOnlyAnAdministratorConnectsToASite|TestTheConnectionOfSomeoneElseIsNotOpenedForThePersonWhoAsks)$'
mutate "a connection is opened before its owner is checked" internal/exchange/confluence_connect.go \
  's.replace("stored, err := s.storedConnectionOf(ctx, id)\n\tif errors.Is(err, errNoCredential) ||", "stored, err := s.storedConnectionOf(ctx, id)\n\tif _, openErr := s.open(stored); err == nil \x26\x26 openErr != nil {\n\t\treturn siteConnection{}, openErr\n\t}\n\tif errors.Is(err, errNoCredential) ||")' $app -run '^TestTheConnectionOfSomeoneElseIsNotOpenedForThePersonWhoAsks$'
mutate "a connection that lived past its day is offered" internal/exchange/confluence_connect.go \
  's.replace(" || stored.expired(s.now()))", " || stored.expired(s.now()) \x26\x26 false)")' $app -run '^TestAConnectionThatLivedPastItsDayIsNotOfferedAnyMore$'
mutate "the clean-up of a read that no job waits for keeps its token" internal/exchange/import.go \
  's.replace("\t\tif err := wipeCredential(ctx, tx, run.ID); err != nil {", "\t\tif err := error(nil); err != nil {")' $app -run '^TestAReadThatNoJobWaitsForIsClearedAndItsTokenWiped$'
mutate "the clean-up keeps the token of a run that ended" internal/exchange/confluence_connect.go \
  's.replace("r.id = c.id AND r.state <> $1)", "r.id = c.id AND r.state <> $1 AND false)")' $app -run '^TestTheCleanUpWipesTheTokenOfARunThatEndedWhateverEndedIt$'
mutate "the clean-up does not end a read past its day" internal/exchange/confluence_connect.go \
  's.replace("c.created_at < now() - $3::interval", "c.created_at < now() + $3::interval")' $app -run '^(TestTheCleanUpEndsAReadWhoseConnectionIsOlderThanADayWhateverItsJobDoes|TestAConnectionThatIsYoungKeepsItsReadWhenTheCleanUpComes)$'
mutate "a read past the day of its connection goes on" internal/exchange/confluence_site_read.go \
  's.replace("if s.now().Sub(connectedAt) > connectionTTL {", "if false {")' $app -run '^(TestAReadWhoseConnectionIsOlderThanADayFailsAndWipesTheToken|TestAReadThatCrossesTheEndOfTheDayOfItsConnectionStops)$'
mutate "a read of someone who is no administrator goes on" internal/exchange/confluence_site_read.go \
  's.replace("if !administers {", "if !administers \x26\x26 false {")' $app -run '^TestAReadStopsWhenTheAdministratorWhoStartedItIsNoneAnyMore$'
mutate "a cancelled read keeps its token" internal/jobs/jobs.go \
  's.replace("action: \"job.cancelled\", hooks: s.cancelled}", "action: \"job.cancelled\"}")' $app -run '^TestACancelledReadOfASiteWipesItsTokenAtOnceAndEndsFailed$'
mutate "a job that failed is put back whatever its read is" internal/jobs/jobs.go \
  's.replace("action: \"job.retried\", hooks: s.retried}", "action: \"job.retried\"}")' $app -run '^(TestAFailedReadOfASiteCannotBePutBackWhenItsRunIsOver|TestAFailedReadThatGoesOnInAnotherJobCannotBePutBackAtTheSameTime)$'
mutate "the hook of a job that changed is not asked" internal/jobs/jobs.go \
  's.replace("if hook, ok := change.hooks[j.Kind]; ok {", "if hook, ok := change.hooks[j.Kind]; ok \x26\x26 false {")' $app -run '^(TestACancelledReadOfASiteWipesItsTokenAtOnceAndEndsFailed|TestAFailedReadOfASiteCannotBePutBackWhenItsRunIsOver)$'
mutate "a read that is ended by a cancel keeps its token" internal/exchange/confluence_connect.go \
  's.replace("return run, true, wipeCredential(ctx, tx, id)", "return run, true, nil")' $app -run '^(TestACancelledReadOfASiteWipesItsTokenAtOnceAndEndsFailed|TestAReadThatNoJobWaitsForIsClearedAndItsTokenWiped|TestTheCleanUpEndsAReadWhoseConnectionIsOlderThanADayWhateverItsJobDoes)$'
mutate "a read that is over is put back" internal/exchange/confluence_connect.go \
  's.replace("if !reading || goesOn {", "if goesOn {")' $app -run '^TestAFailedReadOfASiteCannotBePutBackWhenItsRunIsOver$'
mutate "a read that goes on in another job is put back" internal/exchange/confluence_connect.go \
  's.replace("if !reading || goesOn {", "if !reading {")' $app -run '^TestAFailedReadThatGoesOnInAnotherJobCannotBePutBackAtTheSameTime$'
mutate "a read stopped by the pauses of the site ends for good" internal/exchange/confluence_connect.go \
  's.replace("siteErr.Resumable()", "siteErr.Resumable() \x26\x26 false")' $app -run '^TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests$'
mutate "a read stopped by the pauses of the site loses what it read" internal/exchange/confluence_site_read.go \
  's.replace("errors.As(err, \x26e) \x26\x26 e.Resumable()", "false")' $app -run '^TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests$'
mutate "a token puts a host on the list through the connection route" internal/httpapi/handlers_site_import.go \
  's.replace("p != nil \x26\x26 p.ViaToken {", "p != nil \x26\x26 p.ViaToken \x26\x26 false {")' ./internal/httpapi/ -run '^TestATokenIsRefusedWhenItAsksTheConnectionRouteToPutAHostOnTheList$'
mutate "a host is never put on the list with its connection" internal/exchange/confluence_connect.go \
  's.replace("if len(t.unlisted) > 0 {\n\t\t\tif err := s.outward.AddHostsIn", "if false {\n\t\t\tif err := s.outward.AddHostsIn")' $app -run '^TestTheHostOfASiteIsOnTheListOnlyWhenTheCheckOfTheSitePassed$'
mutate "the check of a confirmed host is made without trusting it" internal/exchange/confluence_connect.go \
  's.replace("door = s.outward.Trusting(t.unlisted)", "door = s.outward")' $app -run '^TestTheHostOfASiteIsOnTheListOnlyWhenTheCheckOfTheSitePassed$'
mutate "a service that trusts a host trusts none" internal/outward/outward.go \
  's.replace("if slices.Contains(s.trusted, strings.ToLower(host)) {", "if false {")' ./internal/outward/ -run '^TestAServiceThatTrustsAHostPassesItAndStillRefusesTheInstanceItself$'
mutate "the switch for private networks opens any host over http" internal/exchange/confluence_connect.go \
  's.replace("siteBase(in.Address, in.CloudID, s.plainSites)", "siteBase(in.Address, in.CloudID, true)")' $app -run '^TestTheSwitchOfAnOperatorForPrivateNetworksDoesNotOpenAnyHostOverHttp$'
mutate "a second start of a connection goes on" internal/exchange/confluence_connect.go \
  's.replace("case started:", "case started \x26\x26 false:")' $app -run '^TestASecondStartOfAConnectionKeepsTheSnapshotOfTheReadThatGoesOn$'
mutate "a second start of a connection takes the snapshot of the first" internal/exchange/confluence_connect.go \
  's.replace("if err := s.claimSiteSlot(start, tx, run.ID); err != nil {", "if err := s.claimSiteSlot(start, tx, run.ID); err != nil {\n\t\t\ts.removeUpload(start, run)")' $app -run '^TestASecondStartOfAConnectionKeepsTheSnapshotOfTheReadThatGoesOn$'
mutate "only the owner removes a connection" internal/exchange/confluence_connect.go \
  's.replace("DELETE FROM import_connections WHERE id = $1 RETURNING created_by", "DELETE FROM import_connections WHERE id = $1 AND false RETURNING created_by")' $app -run '^TestAnyAdministratorMayRemoveAConnectionAndTheAuditSaysWhoseItWas$'
mutate "a token with a control character is kept" internal/exchange/confluence_connect.go \
  's.replace("len(token) > maxTokenBytes || hasControlOrSpace(token)", "len(token) > maxTokenBytes || strings.Contains(token, \" \")")' ./internal/exchange/ -run '^TestATokenOrAPaceThatCannotBeUsedIsRefusedBeforeAnythingIsCalled$'
mutate "an address with a colon goes into the header of a credential" internal/exchange/confluence_connect.go \
  's.replace(" || strings.Contains(email, \":\")", "")' ./internal/exchange/ -run '^TestATokenOrAPaceThatCannotBeUsedIsRefusedBeforeAnythingIsCalled$'
mutate "a download address with an opaque part is not refused as such" internal/outward/stream.go \
  's.replace(" || u.Opaque != \"\"", "")' ./internal/outward/ -run '^TestAnAddressWithAnOpaquePartIsRefusedAsNotPlain$'
mutate "a call of the API may follow a redirect" internal/confluenceapi/client.go \
  's.replace("Redirect: outward.NoRedirect", "Redirect: outward.DownloadHostOnly")' ./internal/confluenceapi/ -run '^TestTheTokenIsSentOnlyAsTheAuthorizationAndIsInNoErrorOrLog$'
mutate "a Retry-After in seconds has no ceiling" internal/confluenceapi/client.go \
  's.replace("return min(time.Duration(min(seconds, int64(longestPause/time.Second)))*time.Second, longestPause), true", "return time.Duration(seconds) * time.Second, true")' ./internal/confluenceapi/ -run '^TestAHugeRetryAfterIsHeldToTheLongestPause$'
mutate "a Retry-After as a date has no ceiling" internal/confluenceapi/client.go \
  's.replace("return min(max(at.Sub(now), 0), longestPause), true", "return max(at.Sub(now), 0), true")' ./internal/confluenceapi/ -run '^TestAHugeRetryAfterIsHeldToTheLongestPause$'
mutate "a negative Retry-After is obeyed" internal/confluenceapi/client.go \
  's.replace("err == nil \x26\x26 seconds >= 0", "err == nil")' ./internal/confluenceapi/ -run '^TestANegativeRetryAfterIsNotObeyedAndTheDoublingWaitApplies$'
mutate "pauses in a row never stop the read" internal/confluenceapi/client.go \
  's.replace("if n >= pausesInARow {", "if false {")' ./internal/confluenceapi/ -run '^TestASiteThatKeepsAskingForPausesStopsTheReadAndItCanGoOnLater$'
mutate "an answer does not start the count of pauses again" internal/confluenceapi/client.go \
  's.replace("c.failed, c.pauses, c.denied[call.Kind] = 0, 0, 0", "c.failed, c.denied[call.Kind] = 0, 0")' ./internal/confluenceapi/ -run '^TestAnAnswerBetweenPausesStartsTheCountOfPausesAgain$'
mutate "a list that names a cursor again is followed" internal/confluenceapi/types.go \
  's.replace("if seen[page.Next] \x26\x26 page.Next != \"\" {", "if false {")' ./internal/confluenceapi/ -run '^(TestAListThatNamesACursorItHadAlreadyIsStoppedAsHostile|TestAListThatNamesTheCursorItWasStartedFromIsStoppedAsHostile)$'
mutate "a list is followed without a limit of pages" internal/confluenceapi/types.go \
  's.replace("if pages >= maxPagesPerList {", "if false {")' ./internal/confluenceapi/ -run '^TestAListIsFollowedNoFurtherThanItsPageLimit$'
mutate "the pauses of the site are no reason to take a read up again" internal/confluenceapi/errors.go \
  's.replace("return e.Class == ClassTooManyFailures || e.Class == ClassTooManyPauses", "return false")' ./internal/confluenceapi/ -run '^TestASiteThatKeepsAskingForPausesStopsTheReadAndItCanGoOnLater$'
mutate "a refused dial names its address in the sentence" internal/confluenceapi/errors.go \
  's.replace("return refusedSentence", "return e.cause.Error()")' ./internal/confluenceapi/ -run '^TestADialRefusalNamesNoAddressInItsSentence$'
mutate "a secret prints its text" internal/confluenceapi/client.go \
  's.replace("func (Secret) String() string { return \"\" }", "func (s Secret) String() string { return string(s) }")' ./internal/confluenceapi/ -run '^TestASecretPrintsAsNothingInAnyFormat$'
mutate "a secret logs its text" internal/confluenceapi/client.go \
  's.replace("func (Secret) LogValue() slog.Value { return slog.StringValue(\"\") }", "func (s Secret) LogValue() slog.Value { return slog.StringValue(string(s)) }")' ./internal/confluenceapi/ -run '^TestASecretPrintsAsNothingInAnyFormat$'
mutate "a secret is written out as JSON" internal/confluenceapi/client.go \
  's.replace("func (Secret) MarshalJSON() ([]byte, error) { return []byte(`\"\"`), nil }", "func (s Secret) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(string(s))), nil }")' ./internal/exchange/ -run '^TestARequestThatHoldsATokenPrintsWithoutIt$'
mutate "a call that never gets its headers waits for ever" internal/outward/stream.go \
  's.replace("\tt.ResponseHeaderTimeout = patience\n", "")' ./internal/outward/ -run '^TestACallToAHostThatNeverSendsHeadersEnds$'
mutate "a call whose handshake stalls waits for ever" internal/outward/stream.go \
  's.replace("\tt.TLSHandshakeTimeout = patience\n", "")' ./internal/outward/ -run '^TestACallToAHostThatStallsTheHandshakeEnds$'

# Wave NC1: the outward exception of one Nextcloud host, the flow cookie, the refresh under a lease,
# and the tokens that go when the connection moves or the person leaves.
mutate "the client of a connection follows a redirect" internal/outward/host.go \
  's.replace("CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },", "")' ./internal/outward/ -run '^TestTheClientOfAConnectionFollowsNoRedirect$'
mutate "a connection on the internal network reaches this machine" internal/outward/host.go \
  's.replace("\t\treturn !c.o.RefuseLoopback\n", "\t\treturn true\n")' ./internal/outward/ -run '^(TestTheExceptionOfOneHostReachesPrivateButNeverTheMachine|TestTheHostOfAConnectionThatResolvesToTheMachineIsRefused)$'
mutate "a connection on the internal network reaches any address" internal/outward/host.go \
  's.replace("\t\treturn isPublic(a) || private\n", "\t\treturn a.IsValid()\n")' ./internal/outward/ -run '^TestTheExceptionOfOneHostReachesPrivateButNeverTheMachine$'
mutate "the client of a connection sends to another host" internal/outward/host.go \
  's.replace("if err != nil || req.URL.Scheme != h.c.scheme || net.JoinHostPort(host, portOf(req.URL)) != h.c.hostPort {", "if err != nil || net.JoinHostPort(host, portOf(req.URL)) == \"\" {")' ./internal/outward/ -run '^TestTheClientOfAConnectionTalksToItsHostOnly$'
mutate "the client of a connection dials another host" internal/outward/host.go \
  's.replace("if err != nil || net.JoinHostPort(canonical, port) != c.hostPort || strings.HasPrefix(c.hostPort, \":\") {", "if err != nil || net.JoinHostPort(canonical, port) == \"\" || strings.HasPrefix(c.hostPort, \":\") {")' ./internal/outward/ -run '^(TestTheClientOfAConnectionTalksToItsHostOnly|TestTheExceptionDoesNotOpenPrivateAddressesForOtherCalls)$'
mutate "a return is taken without its flow cookie" internal/nextcloud/link.go \
  's.replace("if in.Binding == \"\" || subtle.ConstantTimeCompare([]byte(in.Binding), []byte(f.Binding)) != 1 {", "if in.Binding == \"\" || subtle.ConstantTimeCompare([]byte(in.Binding), []byte(f.Binding)) == 2 {")' ./internal/nextcloud/ -run '^TestAReturnWithAForeignFlowCookieIsRefused$'
mutate "the return of a check needs no system administrator" internal/nextcloud/link.go \
  's.replace("\t\tif err != nil || ok {\n\t\t\treturn \"\", err", "\t\tif err != nil || ok || !ok {\n\t\t\treturn \"\", err")' ./internal/nextcloud/ -run '^TestTheReturnOfACheckNeedsASystemAdministrator$'
mutate "a link stores its account for a connection that moved" internal/nextcloud/confirm.go \
  's.replace("if address != conn.Address || clientID != conn.ClientID {", "if false {")' ./internal/nextcloud/ -run '^TestAChangeCommittingWhileTheLinkIsStoredRefusesIt$'
mutate "a link stores its account for a person who left" internal/nextcloud/confirm.go \
  's.replace("\terr = s.MayLink(ctx, tx, person, conn)\n", "\terr = nil\n")' ./internal/nextcloud/ -run '^(TestALinkFinishingAfterTheWorldChangedStoresNothing|TestAChangeCommittingWhileTheLinkIsStoredRefusesIt)$'
mutate "two nodes refresh at once" internal/nextcloud/token.go \
  's.replace(" AND (refreshing_until IS NULL OR refreshing_until < now())", "")' ./internal/nextcloud/ -run '^(TestTwoNodesRefreshingAtOnceSpendTheRefreshTokenOnce|TestNoRowLockIsHeldWhileNextcloudAnswersARefresh)$'
mutate "a node writes its pair after its lease ran out" internal/nextcloud/token.go \
  's.replace("AND connection_id = $2 AND refreshing_until = $6`,", "AND connection_id = $2 AND $6::timestamptz IS NOT NULL`,")' ./internal/nextcloud/ -run '^TestANodeWhoseLeaseWasTakenOverWritesNothing$'
mutate "any failed refresh asks to link again" internal/nextcloud/token.go \
  's.replace("\tcase reasonInvalidGrant:\n\t\treturn \"\", s.markRelink(", "\tcase reasonInvalidGrant, reasonRefused, reasonUnreachable:\n\t\treturn \"\", s.markRelink(")' ./internal/nextcloud/ -run '^TestAnUnreachableNextcloudDoesNotAskToLinkAgain$'
mutate "a connection that moved keeps its accounts" internal/nextcloud/connection.go \
  's.replace("\tif moved {\n\t\ttag, err := tx.Exec(", "\tif false {\n\t\ttag, err := tx.Exec(")' ./internal/nextcloud/ -run '^TestMovingTheConnectionNeedsTheSecretAndRemovesTheAccounts$'
mutate "a disabled person keeps the tokens of linked tools" internal/identity/users.go \
  's.replace("\t_, err := tx.Exec(ctx, \"DELETE FROM tool_accounts WHERE user_id = $1\", id)\n\treturn err", "\treturn nil")' $app -run '^TestLeavingDeletesTheTokensOfLinkedTools$'
mutate "an expired account keeps the tokens of linked tools" internal/identity/lifecycle.go \
  's.replace("\"DELETE FROM tool_accounts WHERE user_id = ANY($1)\", ended)", "\"SELECT $1::uuid[]\", ended)")' $app -run '^TestLeavingDeletesTheTokensOfLinkedTools$'
mutate "the Nextcloud routes answer while their part is off" internal/httpapi/handlers_nextcloud.go \
  's.replace("return s.experimental(features.ExperimentalNextcloud, next)", "_ = features.ExperimentalNextcloud\n\t\treturn next")' $app -run '^TestNextcloudAnswersNotFoundWhileItsExperimentalPartIsOff$'
# Wave NC1, review findings fixed: the address fence, the confirmation from the session, the lease
# guards, the slots of a node, PKCE, and the sealed columns.
mutate "a connection in plain http reaches the internet" internal/outward/host.go \
  's.replace("\t\treturn c.internal && private\n", "\t\treturn c.internal\n")' ./internal/outward/ -run '^TestPlainHTTPNeedsTheInstanceWideSettingAndTheInternalNetwork$'
mutate "plain http needs only the setting of the instance" internal/outward/host.go \
  's.replace("scheme == \"http\" && internal && s.options.AllowPrivate", "scheme == \"http\" && s.options.AllowPrivate")' ./internal/outward/ -run '^TestPlainHTTPNeedsTheInstanceWideSettingAndTheInternalNetwork$'
mutate "a connection off the internal network reaches private addresses" internal/outward/host.go \
  's.replace("\tdefault:\n\t\treturn isPublic(a)\n", "\tdefault:\n\t\treturn isPublic(a) || private\n")' ./internal/outward/ -run '^TestAConnectionOffTheInternalNetworkReachesOnlyTheInternetWhateverTheInstanceAllows$'
mutate "a connection moves while the operator holds the secret" internal/nextcloud/connection.go \
  's.replace("\t\tif moved {\n\t\t\treturn nil, errMovedUnderLock", "\t\tif false {\n\t\t\treturn nil, errMovedUnderLock")' ./internal/nextcloud/ -run '^TestAConnectionDoesNotMoveWhileTheOperatorHoldsTheSecret$'
mutate "another person confirms a waiting link" internal/nextcloud/confirm.go \
  's.replace("if *person == c.UserID {", "if *person == c.UserID || true {")' ./internal/nextcloud/ -run '^(TestAnotherPersonOnTheSameBrowserCannotTakeTheLink|TestATossedFlowCookieLinksNothingToTheVictim)$'
mutate "a link is stored without holding the connection" internal/nextcloud/confirm.go \
  's.replace("WHERE id = $1 FOR SHARE\", conn.ID)", "WHERE id = $1\", conn.ID)")' ./internal/nextcloud/ -run '^TestAChangeCommittingWhileTheLinkIsStoredRefusesIt$'
mutate "a link is stored without holding the person" internal/nextcloud/confirm.go \
  's.replace("SELECT 1 FROM users WHERE id = $1 FOR SHARE\", person)", "SELECT 1 FROM users WHERE id = $1\", person)")' ./internal/nextcloud/ -run '^TestAChangeCommittingWhileTheLinkIsStoredRefusesIt$'
mutate "a new link keeps the lease of a refresh" internal/nextcloud/confirm.go \
  's.replace("access_expires_at = EXCLUDED.access_expires_at, refreshing_until = NULL, needs_relink", "access_expires_at = EXCLUDED.access_expires_at, needs_relink")' ./internal/nextcloud/ -run '^TestALinkDuringARefreshIsNotOverwritten$'
mutate "a return is taken for a connection added again" internal/nextcloud/link.go \
  's.replace("return conn.ID.String() == f.Connection && conn.Address", "return conn.Address")' ./internal/nextcloud/ -run '^(TestAWaitingLinkIsConfirmedOnlyForItsOwnConnection|TestALinkStartedForAnotherConnectionIsRefused)$'
mutate "a return is taken for another address" internal/nextcloud/link.go \
  's.replace("conn.Address == f.Address && conn.ClientID == f.ClientID", "true")' ./internal/nextcloud/ -run '^(TestAWaitingLinkIsConfirmedOnlyForItsOwnConnection|TestAReturnAfterTheAddressChangedIsRefused)$'
mutate "the sign-in carries no PKCE challenge" internal/nextcloud/link.go \
  's.replace("oauth2.S256ChallengeOption(f.Verifier)", "oauth2.SetAuthURLParam(\"code_challenge\", f.Verifier)")' ./internal/nextcloud/ -run '^TestUnlinkingDeletesTheTokens$'
mutate "the exchange sends no PKCE verifier" internal/nextcloud/remote.go \
  's.replace("oauth2.VerifierOption(g.verifier)", "oauth2.SetAuthURLParam(\"code_check\", g.verifier)")' ./internal/nextcloud/ -run '^TestUnlinkingDeletesTheTokens$'
mutate "a refresh that keeps the old refresh token is stored" internal/nextcloud/remote.go \
  's.replace("if pair.refresh == refreshToken {", "if false {")' ./internal/nextcloud/ -run '^TestARefreshThatKeepsTheOldRefreshTokenStoresNothing$'
mutate "Connected tools offers an account the person may no longer use" internal/nextcloud/link.go \
  's.replace("\tcase isForbidden(err):\n\t\tmayLink = false", "\tcase isForbidden(err):\n\t\tmayLink = true")' ./internal/nextcloud/ -run '^TestAPersonNoLongerLetInCannotUseTheirAccount$'
mutate "a person no longer let in cannot see their account to unlink it" internal/nextcloud/link.go \
  's.replace("if !mayLink && account == nil {", "if !mayLink {")' ./internal/nextcloud/ -run '^(TestAPersonNoLongerLetInCannotUseTheirAccount|TestAPersonNoLongerLetInCanUnlinkTheirAccount)$'
mutate "Connected tools shows the tool to a guest without an account" internal/nextcloud/link.go \
  's.replace("if !mayLink && account == nil {", "if false {")' ./internal/nextcloud/ -run '^TestConnectedToolsShowsWhatThePersonMayLink$'
mutate "a person no longer let in uses their account" internal/nextcloud/token.go \
  's.replace("\tif err := s.MayLink(ctx, s.pool, person, conn); err != nil {\n\t\treturn \"\", err", "\tif err := s.MayLink(ctx, s.pool, person, conn); err == errNotLinked {\n\t\treturn \"\", err")' ./internal/nextcloud/ -run '^TestAPersonNoLongerLetInCannotUseTheirAccount$'
mutate "a request that ends stops its refresh" internal/nextcloud/token.go \
  's.replace("context.WithTimeout(context.WithoutCancel(ctx), spendTimeout)", "context.WithTimeout(ctx, spendTimeout)")' ./internal/nextcloud/ -run '^TestARequestThatEndsDuringARefreshStillStoresTheNewPair$'
mutate "a request waiting for another node holds a slot" internal/nextcloud/token.go \
  's.replace("\tif errors.Is(err, pgx.ErrNoRows) {\n\t\t<-s.refreshing\n\t\treturn s.awaitOther(ctx, conn, person)\n\t}\n\tdefer func() { <-s.refreshing }()", "\tdefer func() { <-s.refreshing }()\n\tif errors.Is(err, pgx.ErrNoRows) {\n\t\treturn s.awaitOther(ctx, conn, person)\n\t}")' ./internal/nextcloud/ -run '^TestWaitingForAnotherNodeHoldsNoSlot$'
mutate "a node runs more refreshes at once" internal/nextcloud/nextcloud.go \
  's.replace("make(chan struct{}, maxRefreshesPerNode)", "make(chan struct{}, maxRefreshesPerNode+1)")' ./internal/nextcloud/ -run '^TestANodeRunsAtMostFourRefreshesAtOnce$'
mutate "a node without its lease asks to link again" internal/nextcloud/token.go \
  's.replace("AND refreshing_until = $3`,\n\t\t\tperson, conn, lease)", "AND $3::timestamptz IS NOT NULL`,\n\t\t\tperson, conn, lease)")' ./internal/nextcloud/ -run '^TestANodeWithoutItsLeaseLeavesTheAccountAsItIs$'
mutate "a node without its lease ends the lease of another" internal/nextcloud/token.go \
  's.replace("AND refreshing_until = $3`, person, conn, lease)", "AND $3::timestamptz IS NOT NULL`, person, conn, lease)")' ./internal/nextcloud/ -run '^TestANodeWithoutItsLeaseLeavesTheAccountAsItIs$'
mutate "a lease taken over says the account is gone" internal/nextcloud/token.go \
  's.replace("\tif linked {\n\t\treturn errMoment", "\tif linked {\n\t\treturn errNotLinked")' ./internal/nextcloud/ -run '^TestANodeWhoseLeaseWasTakenOverWritesNothing$'
mutate "logging out leaves the round trips through Nextcloud open" internal/httpapi/handlers.go \
  's.replace("\tif s.deps.Nextcloud != nil {\n\t\tif err := s.deps.Nextcloud.EndRoundTrips(", "\tif false {\n\t\tif err := s.deps.Nextcloud.EndRoundTrips(")' $app -run '^TestLoggingOutEndsARoundTripThroughNextcloud$'
mutate "the Nextcloud connection changes without a fresh login" internal/httpapi/handlers_nextcloud.go \
  's.replace("system := Sensitive(Permission(identity.PermSystemAdministrator))", "system := SessionOnly(Permission(identity.PermSystemAdministrator))")' $app -run '^TestChangingTheNextcloudConnectionNeedsAFreshLogin$'
mutate "anonymising keeps the tokens of linked tools" internal/identity/lifecycle.go \
  's.replace("\"signing_confirmations\", \"tool_accounts\"}", "\"signing_confirmations\"}")' $app -run '^TestAnonymisingDeletesTheTokensOfLinkedTools$'
mutate "the Nextcloud flow cookie may be set from a neighbouring site" internal/httpapi/server.go \
  's.replace("s.nextcloudCookie = \"__Host-\" + nextcloudCookie", "s.nextcloudCookie = \"__Secure-\" + nextcloudCookie")' $app -run '^TestTheNextcloudFlowCookieIsAHostCookieOnHTTPS$'
mutate "the Nextcloud flow cookie leaves the root" internal/nextcloud/nextcloud.go \
  's.replace("const FlowCookiePath = \"/\"", "const FlowCookiePath = \"/api/v1/tools/nextcloud\"")' $app -run '^TestTheNextcloudFlowCookieIsAHostCookieOnHTTPS$'
mutate "a new master key leaves the office password sealed with the old one" internal/app/keyrotation.go \
  's.replace("WHERE id::text = $1 AND office_password_sealed = $3`}", "WHERE id::text = $1 AND office_password_sealed = $3 AND false`}")' $app -run '^TestResealReachesTheSecretsOfTheConnections$'
# Wave NC1, rebased onto TK2: the routes of the connection keep the scopes of spec 129, D32.
mutate "the Nextcloud connection is read with the system scope" internal/httpapi/scopes.go \
  's.replace(/("GET \/api\/v1\/admin\/tool-connections":\s+)"admin\.settings:read"/, "$1\"admin.system:read\"")' $httpapi -run '^TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames$'
mutate "a token links a Nextcloud account" internal/httpapi/scopes.go \
  's.replace(/("POST \/api\/v1\/me\/tools\/nextcloud\/link":\s+)identity\.ScopeNone/, "$1\"profile:write\"")' $httpapi -run '^TestEveryGranularScopeOfARouteIsTheOneTheInventoryNames$'
# Wave NC1, after Semgrep: a return from Nextcloud lands only on a fixed path, whatever it carries.
mutate "a return from Nextcloud goes where its query says" internal/httpapi/handlers_nextcloud.go \
  's.replace("http.Redirect(w, r, path, http.StatusFound)", "http.Redirect(w, r, path+r.URL.Query().Get(\"return\"), http.StatusFound)")' $app -run '^TestAHostileReturnFromNextcloudLandsOnlyOnAFixedPath$'
mutate "an unknown landing of a Nextcloud return has no fixed path" internal/httpapi/handlers_nextcloud.go \
  's.replace("\tpath := nextcloud.PathLinkFailed\n", "\tpath := \"\"\n")' $httpapi -run '^TestEveryLandingOfANextcloudReturnIsAFixedPath$'
# Wave FX26: only the end of a source ends a file, and which addresses no call out reaches.
mutate "a source that breaks off is a whole file" internal/storage/encrypted.go \
  's.replace("if err == io.EOF {", "if err == io.EOF || err == io.ErrUnexpectedEOF {")' ./internal/storage/ -run '^TestASourceThatBreaksOff(StoresNothing|LeavesTheEarlierFile)$'
mutate "an error that wraps the end is the end" internal/storage/encrypted.go \
  's.replace("if err == io.EOF {", "if errors.Is(err, io.EOF) {")' ./internal/storage/ -run '^TestASourceThatBreaksOffStoresNothing$'
mutate "a file whose start cannot be read opens as a plain one" internal/storage/encrypted.go \
  's.replace("\tn, err := readUpTo(f, head)\n\tif err != nil {\n\t\t_ = f.Close()\n\t\treturn nil, err\n", "\tn, err := readUpTo(f, head)\n\tif false \x26\x26 err != nil {\n\t\t_ = f.Close()\n\t\treturn nil, err\n")' ./internal/storage/ -run '^TestAStoredFileWhoseStartCannotBeReadIsNotTakenForAPlainOne$'
mutate "a file whose start cannot be read counts as not encrypted" internal/storage/encrypted.go \
  's.replace("\tn, err := readUpTo(f, head)\n\tif err != nil {\n\t\treturn 0, false, err\n", "\tn, err := readUpTo(f, head)\n\tif false \x26\x26 err != nil {\n\t\treturn 0, false, err\n")' ./internal/storage/ -run '^TestAStoredFileWhoseStartCannotBeReadIsNotTakenForAPlainOne$'
mutate "a file whose start cannot be read has no wrapped key" internal/storage/encrypted.go \
  's.replace("\tn, err := readUpTo(f, head)\n\tif err != nil {\n\t\treturn nil, err\n\t}\n\tif _, encrypted", "\tn, err := readUpTo(f, head)\n\tif false \x26\x26 err != nil {\n\t\treturn nil, err\n\t}\n\tif _, encrypted")' ./internal/storage/ -run '^TestAStoredFileWhoseStartCannotBeReadIsNotTakenForAPlainOne$'
mutate "a verdict rests on a part of a file" internal/virusscan/virusscan.go \
  's.replace("if readErr == io.EOF {", "if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {")' $vscan -run '^TestAFileIsSentToItsEndOrGivesItsError$'
mutate "a helper that breaks off is not named" internal/exchange/office.go \
  's.replace("\t\ta.broke = true\n", "\t\ta.broke = false\n")' $app -run '^TestAPreviewThatStopsEarlyIsMadeAgain$'
mutate "a part of a preview is kept" internal/storage/encrypted.go \
  's.replace("if err == io.EOF {", "if err == io.EOF || err == io.ErrUnexpectedEOF {")' $app -run '^(TestAPreviewThatStopsEarlyIsMadeAgain|TestAFileCutShortInsideAnArchiveIsNotImported)$'
mutate "a source that fails with its context counts as a fault" internal/storage/storage.go \
  's.replace("err != nil \x26\x26 err != io.EOF \x26\x26 c.ctx.Err() != nil", "false")' ./internal/storage/ -run '^TestASourceThatFailsWithItsContextGivesTheErrorOfTheContext$'
mutate "the NAT64 prefixes of a network count as public" internal/outward/outward.go \
  's.replace("\tnat64Local,\n", "")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "Teredo counts as public" internal/outward/outward.go \
  's.replace("\tnetip.MustParsePrefix(\"2001::/32\"), // Teredo (RFC 4380)\n", "")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "6to4 counts as public" internal/outward/outward.go \
  's.replace("\tsixToFour,\n", "")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "site-local addresses count as public" internal/outward/outward.go \
  's.replace("\tnetip.MustParsePrefix(\"fec0::/10\"), // site-local, given up by RFC 3879\n", "")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "a zone makes a reserved address public" internal/outward/outward.go \
  's.replace("\ta = plainAddress(a)\n\treturn a.IsValid()", "\ta = a.Unmap()\n\treturn a.IsValid()")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "the services of a platform count as public" internal/outward/outward.go \
  's.replace("!a.IsLoopback() \x26\x26 !isLinkLocalOrPlatform(a) \x26\x26", "!a.IsLoopback() \x26\x26 !a.IsLinkLocalUnicast() \x26\x26")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "the setting for private networks opens every address" internal/outward/outward.go \
  's.replace("(o.AllowPrivate \x26\x26 !isLinkLocalOrPlatform(a) \x26\x26 !isGivenUp(a))", "o.AllowPrivate")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a link-local address counts as one of a private network" internal/outward/outward.go \
  's.replace("a.IsLinkLocalUnicast() || slices.Contains(platformAddresses, a)", "slices.Contains(platformAddresses, a)")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a zone hides an address of a platform" internal/outward/outward.go \
  's.replace("\ta = plainAddress(a)\n\tif a.IsLinkLocalUnicast()", "\ta = a.Unmap()\n\tif a.IsLinkLocalUnicast()")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "an address of a platform is reached inside another" internal/outward/outward.go \
  's.replace("return slices.ContainsFunc(carriedIPv4(a), isLinkLocalOrPlatform)", "return false")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "6to4 hides the address it carries" internal/outward/outward.go \
  's.replace("\tcase sixToFour.Contains(a):\n\t\treturn []netip.Addr{netip.AddrFrom4([4]byte(b[2:6]))}\n", "")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "NAT64 hides the address it carries" internal/outward/outward.go \
  's.replace("\tcase nat64.Contains(a):\n\t\treturn []netip.Addr{netip.AddrFrom4([4]byte(b[12:16]))}\n", "")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a connection on the internal network reaches the services of a platform" internal/outward/host.go \
  's.replace("!isSharedOrReserved(a) \x26\x26 !isLinkLocalOrPlatform(a)", "!isSharedOrReserved(a)")' ./internal/outward/ -run '^TestAConnectionOnTheInternalNetworkNeverReachesThePlatformsAddresses$'
mutate "a zone hides an address of this machine's own ranges" internal/outward/outward.go \
  's.replace("func isLoopbackOrUnspecified(a netip.Addr) bool {\n\ta = plainAddress(a)\n", "func isLoopbackOrUnspecified(a netip.Addr) bool {\n\ta = a.Unmap()\n")' ./internal/outward/ -run '^(TestTheWholeOfTheThisNetworkRangesIsRefusedWhateverPrivateSays|TestALiteralAddressOfTheMachineIsRefusedAsAnAddressToCall)$'
mutate "a NAT64 prefix of a network of 48 bits hides an address" internal/outward/outward.go \
  's.replace("\t\t\tnetip.AddrFrom4([4]byte{b[6], b[7], b[9], b[10]}),\n", "")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a NAT64 prefix of a network of 56 bits hides an address" internal/outward/outward.go \
  's.replace("\t\t\tnetip.AddrFrom4([4]byte{b[7], b[9], b[10], b[11]}),\n", "")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a NAT64 prefix of a network of 64 bits hides an address" internal/outward/outward.go \
  's.replace("\t\t\tnetip.AddrFrom4([4]byte(b[9:13])),\n", "")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a NAT64 prefix of a network of 96 bits hides an address" internal/outward/outward.go \
  's.replace("\t\t\tnetip.AddrFrom4([4]byte(b[9:13])),\n\t\t\tnetip.AddrFrom4([4]byte(b[12:16])),\n", "\t\t\tnetip.AddrFrom4([4]byte(b[9:13])),\n")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of Azure is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"168.63.129.16\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of Alibaba Cloud is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"100.100.100.200\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of AWS, instance metadata is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"fd00:ec2::254\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of AWS, credentials of a pod is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"fd00:ec2::23\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of Google Cloud is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"fd20:ce::254\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "the address of Oracle Cloud is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"fd00:c1::a9fe:a9fe\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a preview of the earlier form is shown" internal/exchange/previews.go \
  's.replace("hex.EncodeToString(raw) + PreviewForm, nil", "hex.EncodeToString(raw) + earlierPreviewForm, nil")' $app -run '^TestAPreviewOfTheEarlierFormIsMadeAgainWhenTheFileIsOpened$'
mutate "a browser keeps a preview of the earlier form" internal/httpapi/handlers_files.go \
  's.replace("sha256Hex + exchange.PreviewForm", "sha256Hex + strings.TrimSuffix(exchange.PreviewForm, \"2\")")' $httpapi -run '^TestAPreviewTagMatchesTheTagOrAStarAndNothingElse$'
mutate "the clean-up of previews takes files elsewhere" internal/exchange/previews.go \
  's.replace("isPreview \x26\x26 isForm", "(isPreview || true) \x26\x26 isForm")' ./internal/exchange/ -run '^TestTheCleanUpOfEarlierPreviewsTakesNothingElse$'
mutate "the clean-up of previews takes names of another form" internal/exchange/previews.go \
  's.replace("isPreview \x26\x26 isForm", "isPreview \x26\x26 (isForm || true)")' ./internal/exchange/ -run '^TestTheCleanUpOfEarlierPreviewsTakesNothingElse$'
mutate "the clean-up of previews takes a name with another hash" internal/exchange/previews.go \
  's.replace(" \x26\x26 len(raw) == sha256.Size", "")' ./internal/exchange/ -run '^TestTheCleanUpOfEarlierPreviewsTakesNothingElse$'
mutate "the clean-up takes the previews of this release" internal/exchange/previews.go \
  's.replace("previewHash(obj.Key, earlierPreviewForm)", "previewHash(obj.Key, PreviewForm)")' ./internal/exchange/ -run '^TestTheCleanUpOfEarlierPreviewsTakesNothingElse$'
mutate "the clean-up takes a preview that was just written" internal/exchange/previews.go \
  's.replace(" || !obj.Modified.Before(p.before)", "")' ./internal/exchange/ -run '^TestTheCleanUpOfEarlierPreviewsTakesNothingElse$'
mutate "the clean-up of previews never rests" internal/exchange/previews.go \
  's.replace("removed > 0 \x26\x26 removed%earlierPreviewBatch == 0", "false")' ./internal/exchange/ -run '^TestEarlierPreviewsGoABatchAtATime$'
mutate "the clean-up of previews hides an error" internal/exchange/previews.go \
  's.replace("if err := p.store.Delete(ctx, obj.Key); err != nil {", "if err := p.store.Delete(ctx, obj.Key); err != nil \x26\x26 false {")' ./internal/exchange/ -run '^TestACleanUpOfEarlierPreviewsThatFailsSaysSo$'
mutate "previews of the earlier form stay for ever" internal/exchange/previews.go \
  's.replace("return earlierPreviews{store: s.store, before: time.Now().Add(-earlierPreviewMinAge), pause: pauseBetweenBatches}.purge(ctx, listed)", "return nil")' $app -run '^TestTheCleanUpTakesEarlierPreviewsAndLeavesTheFileAndItsNewOne$'
mutate "an IPv4-compatible address counts as public" internal/outward/outward.go \
  's.replace("\tipv4Compatible,\n", "")' ./internal/outward/ -run '^TestAddressesThatLeadElsewhereAreNotPublic$'
mutate "the setting for private networks opens IPv4-compatible addresses" internal/outward/outward.go \
  's.replace(" \x26\x26 !isGivenUp(a)", "")' ./internal/outward/ -run '^TestAnIPv4CompatibleAddressIsRefusedWhateverPrivateSays$'
mutate "the loopback of IPv6 counts as given up" internal/outward/outward.go \
  's.replace(" \x26\x26 !a.IsLoopback() \x26\x26 !a.IsUnspecified()\n}", "\n}")' ./internal/outward/ -run '^TestAnIPv4CompatibleAddressIsRefusedWhateverPrivateSays$'
mutate "an address of this machine is reached inside another" internal/outward/outward.go \
  's.replace(" || slices.ContainsFunc(carriedIPv4(plainAddress(a)), o.isThisMachineAddress)", "")' ./internal/outward/ -run '^TestAnAddressThatCarriesOneOfThisMachineIsRefusedWhateverPrivateSays$'
mutate "an empty place of a NAT64 address reads as this machine" internal/outward/outward.go \
  's.replace("return slices.DeleteFunc(places, func(place netip.Addr) bool { return place.As4()[0] == 0 })", "return places")' ./internal/outward/ -run '^TestAnAddressThatCarriesOneOfThisMachineIsRefusedWhateverPrivateSays$'
mutate "the address of Scaleway is reached" internal/outward/outward.go \
  's.replace("\tnetip.MustParseAddr(\"fd00:42::42\"),", "\t")' ./internal/outward/ -run '^TestLinkLocalAndPlatformAddressesAreRefusedWhateverPrivateSays$'
mutate "a reader who leaves counts as a failure of the helper" internal/exchange/office.go \
  's.replace("if err != nil \x26\x26 parent.Err() != nil {", "if false {")' $app -run '^TestAReaderWhoLeavesDuringAConversionIsNoFailureOfTheHelper$'
mutate "a verdict rests on a file whose error wraps the end" internal/virusscan/virusscan.go \
  's.replace("if readErr == io.EOF {", "if errors.Is(readErr, io.EOF) {")' $vscan -run '^TestAFileIsSentToItsEndOrGivesItsError$'

# Spec 129, wave TK3: MCP's tools need the granular scopes of their routes, a refusal at /mcp names
# every scope that is lacking, and an app that asks for granular scopes gets no more than it asked.
mutate "an app is offered a granular change of Administration while administration through assistants is off" internal/assistants/consent.go \
  's.replace("if identity.ClassicScopeOf(scope) == identity.ScopeAdminWrite \x26\x26", "if scope == identity.ScopeAdminWrite \x26\x26")' $app -run '^TestGranularScopesOfAdministrationKeepTheRulesOfTheirClassicScope$'
mutate "an app that asked for granular scopes is given more" internal/assistants/consent.go \
  's.replace("return !slices.Contains(asked, scope) }", "return false }")' $app -run '^(TestAnAppAskingGranularScopesGetsNothingItDidNotAskFor|TestAMixedRequestIsNarrowedAndNeverWidened)$'
mutate "a request of classic scopes is offered granular ones" internal/assistants/consent.go \
  's.replace("\treturn identity.IsGranularScope\n", "\treturn func(string) bool { return false }\n")' $app -run '^TestAClassicRequestKeepsItsScreenAndOffersNoGranularScope$'
mutate "what an app asked for is read from the answer" internal/assistants/consent.go \
  's.replace("offeredScopes(who, trusted, a, ar.GetRequestedScopes())", "offeredScopes(who, trusted, a, d.Scopes)")' $app -run '^TestAnAppAskingGranularScopesGetsNothingItDidNotAskFor$'
mutate "a read-only instance offers an app a granular change" internal/assistants/consent.go \
  's.replace("return a.InForce() == settings.AssistantsReadOnly \x26\x26", "return false \x26\x26")' $app -run '^TestAReadOnlyInstanceOffersOnlyGranularScopesThatRead$'
mutate "apps may ask only for classic scopes" internal/assistants/clients.go \
  's.replace("slices.Concat(identity.ChoosableScopes, identity.ChoosableGranularScopes())", "identity.ChoosableScopes")' $app -run '^TestAnAppReadsBothStylesInTheDiscoveryDocuments$'
mutate "a tool needs only the first scope of its routes" internal/mcp/catalogue.go \
  's.replace("\t\tt.scopes = scopes\n", "\t\tt.scopes = scopes[:min(1, len(scopes))]\n")' $httpapi -run '^TestAToolIsOfferedOnlyWithEveryScopeOfItsRoutes$'
mutate "a tool is built for a route without a scope" internal/mcp/catalogue.go \
  's.replace("\x26\x26 !identity.IsGranularScope(scope) {", "\x26\x26 false {")' $mcp -run '^TestACatalogueIsNotBuiltForARouteWithoutAScope$'
mutate "the tree of a space needs the scope of a page" internal/mcp/catalogue.go \
  's.replace("if held.Contains(c.treeScope) {", "if held.Contains(c.pageScope) {")' $mcp -run '^TestEachResourceNeedsTheScopeOfItsOwnRoute$'
mutate "a tool that changes says it only reads" internal/mcp/tools.go \
  's.replace("!identity.ScopeIs(s, identity.ClassReads)", "false")' $httpapi -run '^TestEveryClassicCredentialIsOfferedExactlyTheToolsItHadBefore$'
mutate "a call without its scopes is not challenged" internal/httpapi/handlers_mcp.go \
  's.replace("if !s.mcpScopesHeld(", "if false \x26\x26 !s.mcpScopesHeld(")' $app -run '^TestAConnectionOfAnAppIsChallengedAsAToken$'
mutate "a challenge names only the first scope lacking" internal/httpapi/credentials.go \
  's.replace("strings.Join(refusal.named, \" \")+\x60", "refusal.named[0]+\x60")' $app -run '^TestAToolOfSeveralRoutesIsRefusedWithEveryScopeItLacksInOneChallenge$'
mutate "the challenge of /mcp names no resource" internal/httpapi/mcp_challenge.go \
  's.replace("parameter: s.deps.Assistants.ResourceMetadataParameter()", "parameter: \"\"")' $app -run '^TestAToolOfSeveralRoutesIsRefusedWithEveryScopeItLacksInOneChallenge$'
mutate "a scope a read-only instance withholds is asked for" internal/httpapi/mcp_challenge.go \
  's.replace("if len(scopesInMode(demand.Needed, mode)) < len(demand.Needed) {", "if false \x26\x26 len(scopesInMode(demand.Needed, mode)) < len(demand.Needed) {")' $app -run '^TestOnlyAMissingScopeIsChallenged$'
mutate "a challenged call does not count against the limits" internal/httpapi/mcp_challenge.go \
  's.replace("limit != \"\" {", "limit == \"x\" {")' $app -run '^TestAChallengedCallCountsAgainstTheLimitsOfTheToken$'
mutate "a challenge names only the scopes that are lacking" internal/httpapi/mcp_challenge.go \
  's.replace("named: demand.Needed,", "named: demand.Lacking,")' $app -run '^TestAnAppThatAsksForWhatTheChallengeNamesCanThenCallTheTool$'
mutate "a refused read counts as a change" internal/httpapi/mcp_challenge.go \
  's.replace("read.Method = http.MethodGet", "read.Method = http.MethodPost")' $app -run '^TestARefusedReadIsNotCountedAsAChange$'
mutate "a tool without routes or methods is built" internal/mcp/catalogue.go \
  's.replace("if len(t.routes) == 0 \x26\x26 t.methods == nil {", "if false \x26\x26 t.methods == nil {")' $mcp -run '^TestACatalogueIsNotBuiltForAToolWithoutRoutesOrMethods$'
mutate "a message is read without regard to the case of its keys" internal/mcp/catalogue.go \
  's.replace("raw, held := object[key]\n", "raw, held := object[key]\n\tfor other, value := range object {\n\t\tif strings.EqualFold(other, key) \x26\x26 other != key {\n\t\t\traw, held = value, true\n\t\t}\n\t}\n")' $mcp -run '^TestAMessageIsReadByItsExactKeys$'
mutate "an app nobody trusted is offered Administration" internal/assistants/consent.go \
  's.replace("(!trustedAdmin || !who.Administrator)", "(!who.Administrator)")' $app -run '^TestAnUntrustedAppIsOfferedNoGranularScopeOfAdministration$'
mutate "someone who is no administrator gives Administration" internal/assistants/consent.go \
  's.replace("(!trustedAdmin || !who.Administrator)", "(!trustedAdmin)")' $app -run '^TestATrustedAppGivesNoAdministrationToSomeoneWhoIsNotAnAdministrator$'
mutate "a stale login gives Administration to an app" internal/assistants/consent.go \
  's.replace("case time.Since(who.ConfirmedAt) > identity.ReauthWindow:", "case false \x26\x26 time.Since(who.ConfirmedAt) > identity.ReauthWindow:")' $app -run '^TestAGranularReadOfAdministrationNeedsAFreshLogin$'
mutate "a connection that reaches Administration lasts 90 days" internal/assistants/consent.go \
  's.replace("case d.Days > maxAdminGrantDays:", "case false:")' $app -run '^TestGranularScopesOfAdministrationKeepTheRulesOfTheirClassicScope$'
mutate "a connection limited to spaces reaches Administration" internal/assistants/consent.go \
  's.replace("case len(d.Spaces) > 0:", "case false:")' $app -run '^TestGranularScopesOfAdministrationKeepTheRulesOfTheirClassicScope$'

# Spec 126, wave OF1: every check on a call of the office engine, what a save rests on, and the listener.
office=./internal/officedocs/
mutate "a call without a proof of the engine passes" internal/officedocs/calls.go \
  's.replace("if err := engine.Incoming(ctx, in); err != nil {", "if err := engine.Incoming(ctx, in); err != nil \x26\x26 false {")' $app -run '^TestACallTheEngineDidNotMakeIsRefused$'
mutate "a token nobody made goes on to the proof" internal/officedocs/calls.go \
  's.replace("\tif !found {\n", "\tif false \x26\x26 !found {\n")' $app -run '^TestAStrangerCannotMakeKenwerkCallTheEngine$'
mutate "an expired token of the engine works" internal/officedocs/calls.go \
  's.replace("if t.expired {", "if false \x26\x26 t.expired {")' $app -run '^TestAnExpiredTokenIsRefused$'
mutate "a token of an ended session works" internal/officedocs/calls.go \
  's.replace("if t.ended {", "if false \x26\x26 t.ended {")' $app -run '^TestEndingTheSessionOfAFileCutsEveryoneOff$'
mutate "a token knows no end of the session of its file" internal/officedocs/tokens.go \
  's.replace("s.file_id IS DISTINCT FROM t.file_id", "false")' $app -run '^TestEndingTheSessionOfAFileCutsEveryoneOff$'
mutate "a token of the engine outlives its login" internal/officedocs/calls.go \
  's.replace("if errors.Is(err, identity.ErrNoSession) {", "if false \x26\x26 errors.Is(err, identity.ErrNoSession) {")' $app -run '^TestATokenEndsWithTheLoginThatMadeIt$'
mutate "a token of the engine works on the login of someone else" internal/officedocs/calls.go \
  's.replace("if p.User.ID != t.userID || p.NeedsSecondFactor {", "if p.NeedsSecondFactor {")' $app -run '^TestATokenEndsWithTheLoginThatMadeIt$'
mutate "a token of the engine works on half a login" internal/officedocs/calls.go \
  's.replace("if p.User.ID != t.userID || p.NeedsSecondFactor {", "if p.User.ID != t.userID {")' $app -run '^TestATokenEndsWithTheLoginThatMadeIt$'
mutate "a token of the engine reaches another file" internal/officedocs/calls.go \
  's.replace("if in.File != t.fileName() {", "if false \x26\x26 in.File != t.fileName() {")' $app -run '^(TestATokenReachesNoFileButItsOwn|TestAnOlderVersionOpensToReadUnderANameOfItsOwn)$'
mutate "a call of the engine asks no right to view" internal/officedocs/calls.go \
  's.replace("s.files.VersionFor(ctx, c, t.attachmentID, t.viewedVersion)", "s.files.Newest(ctx, s.pool, t.attachmentID)")' $app -run '^TestAPersonWhoMayNoLongerViewThePageLosesTheFileAtOnce$'
mutate "a token to view changes the file" internal/officedocs/calls.go \
  's.replace("if call.token.mode != ModeEdit {", "if false \x26\x26 call.token.mode != ModeEdit {")' $app -run '^TestATokenToViewNeverChangesTheFile$'
mutate "a person without the right to edit changes the file through the engine" internal/officedocs/calls.go \
  's.replace("\tif !allowed {\n", "\tif false \x26\x26 !allowed {\n")' $app -run '^TestAPersonWhoMayNoLongerEditThePageOnlyReadsIt$'
mutate "refused calls fill the audit log" internal/officedocs/refusals.go \
  's.replace("n > s.refusals.max {", "n > 1000 {")' $app -run '^TestRefusedCallsCannotFillTheAuditLog$'
mutate "calls of strangers use up the refusals of known tokens" internal/officedocs/refusals.go \
  's.replace("s.refusals.take(c.caller.UserID, time.Now())", "s.refusals.take(uuid.Nil, time.Now())")' $app -run '^(TestRefusedCallsCannotFillTheAuditLog|TestTheRefusalsOfOnePersonHideNobodyElse)$'
mutate "editing in the engine asks no right to add files" internal/officedocs/officedocs.go \
  's.replace("return allowed(permissions.PageEdit) \x26\x26 allowed(permissions.AttachmentAdd), nil", "return allowed(permissions.PageEdit), nil")' $app -run '^TestEditingTakesTheRightToAddFilesToo$'
mutate "editing in the engine asks no right to edit the page" internal/officedocs/officedocs.go \
  's.replace("return allowed(permissions.PageEdit) \x26\x26 allowed(permissions.AttachmentAdd), nil", "return allowed(permissions.AttachmentAdd), nil")' $app -run '^(TestEditingTakesTheRightToAddFilesToo|TestAPersonWhoMayNoLongerEditThePageOnlyReadsIt)$'
mutate "an API token opens a file in the engine" internal/officedocs/tokens.go \
  's.replace("if !ok || p.ViaToken || ", "if !ok || ")' $app -run '^TestAnAPITokenOpensNoFileInTheEngine$'
mutate "half a login opens a file in the engine" internal/officedocs/tokens.go \
  's.replace(" || p.NeedsSecondFactor {", " {")' $app -run '^TestAnAPITokenOpensNoFileInTheEngine$'
mutate "a file in quarantine opens in the engine" internal/officedocs/tokens.go \
  's.replace("attachments.RequireOutOfQuarantine(file); err != nil {", "attachments.RequireOutOfQuarantine(file); err != nil \x26\x26 false {")' $app -run '^TestAFileInQuarantineReachesNoEngine$'
mutate "an older version opens to edit" internal/officedocs/tokens.go \
  's.replace("if in.Version != 0 {", "if false \x26\x26 in.Version != 0 {")' $app -run '^TestAnOlderVersionOpensToReadUnderANameOfItsOwn$'
mutate "a token of the engine lives as long as its login" internal/officedocs/tokens.go \
  's.replace("limit.Before(expires) {", "false \x26\x26 limit.Before(expires) {")' $app -run '^TestATokenLivesNoLongerThanItsLogin$'
mutate "a person holds any number of tokens of the engine" internal/officedocs/tokens.go \
  's.replace("ORDER BY created_at DESC, id DESC OFFSET $2)", "ORDER BY created_at DESC, id DESC OFFSET $2 + 100)")' $app -run '^TestTheSixthOpenFileEndsTheFirst$'
mutate "a person closes the token of someone else" internal/officedocs/tokens.go \
  's.replace("WHERE token_hash = $1 AND user_id = $2", "WHERE token_hash = $1 AND $2::uuid IS NOT NULL")' $app -run '^TestTheEngineStillSavesShortlyAfterItsPersonLeft$'
mutate "a file keeps its name in the engine when its session ends" internal/officedocs/tokens.go \
  's.replace("SET file_id = $2, lock_value", "SET file_id = COALESCE(file_id, $2), lock_value")' $app -run '^TestEndingTheSessionOfAFileCutsEveryoneOff$'
mutate "a new session starts under the lock of the old one" internal/officedocs/tokens.go \
  's.replace("SET file_id = $2, lock_value = NULL, lock_expires_at = NULL", "SET file_id = $2")' $app -run '^TestEndingTheSessionOfAFileCutsEveryoneOff$'
mutate "a lock is taken from whoever holds it" internal/officedocs/locks.go \
  's.replace(" AND (lock_value IS NULL OR lock_expires_at <= now() OR lock_value = $3)", "")' $app -run '^TestLocksFollowTheProtocolAndBelongToNoPerson$'
mutate "a call of an ended session locks the next one" internal/officedocs/locks.go \
  's.replace("WHERE attachment_id = $1 AND file_id = $2 AND (lock_value", "WHERE attachment_id = $1 AND $2::uuid IS NOT NULL AND (lock_value")' $app -run '^TestACallFromBeforeTheEndOfASessionTakesNoLockInTheNext$'
mutate "a lock that ran out is refreshed" internal/officedocs/locks.go \
  's.replace("lock_value = $3 AND lock_expires_at > now()`\n\treplaceLockSQL", "lock_value = $3`\n\treplaceLockSQL")' $app -run '^TestALockThatRanOutHoldsNothing$'
mutate "a lock that ran out is replaced" internal/officedocs/locks.go \
  's.replace("lock_value = $5 AND lock_expires_at > now()", "lock_value = $5")' $app -run '^TestALockThatRanOutHoldsNothing$'
mutate "a lock that ran out still shows" internal/officedocs/locks.go \
  's.replace("SELECT CASE WHEN lock_expires_at > now() THEN lock_value ELSE \x27\x27 END", "SELECT lock_value")' $app -run '^TestALockThatRanOutHoldsNothing$'
mutate "anything is a lock" internal/officedocs/locks.go \
  's.replace("\tif !validLock(value) {", "\tif false \x26\x26 !validLock(value) {")' $app -run '^TestWhatIsNoLockAndNoCallOfTheProtocolIsRefused$'
mutate "a lock is changed without the right to edit" internal/officedocs/locks.go \
  's.replace("s.requireEdit(ctx, s.pool, call, call.file.PageID); err != nil {", "s.requireEdit(ctx, s.pool, call, call.file.PageID); err != nil \x26\x26 false {")' $app -run '^(TestATokenToViewNeverChangesTheFile|TestAPersonWhoMayNoLongerEditThePageOnlyReadsIt)$'
mutate "a save is decided only before its body" internal/officedocs/save.go \
  's.replace("\t\t\treturn s.allowSave(ctx, tx, call, in, current)\n", "\t\t\treturn nil\n")' $app -run '^(TestASaveIsDecidedAgainAfterItsBody|TestTwoSavesOfOneVersionAtOnceDoNotBothGoThrough)$'
mutate "a save is decided only after its body" internal/officedocs/save.go \
  's.replace("s.allowSave(ctx, s.pool, call, in, call.file); err != nil {", "s.allowSave(ctx, s.pool, call, in, call.file); err != nil \x26\x26 false {")' $app -run '^TestATokenToViewNeverChangesTheFile$'
mutate "a save goes into the session after its own" internal/officedocs/save.go \
  's.replace(" || (err == nil \x26\x26 fileID != call.token.fileID)", "")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a save goes on after its token expired" internal/officedocs/save.go \
  's.replace("\tif !open {\n", "\tif false \x26\x26 !open {\n")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "the lock changes between the check of a save and its version" internal/officedocs/save.go \
  's.replace("WHERE attachment_id = $1 FOR UPDATE`", "WHERE attachment_id = $1`")' $app -run '^TestNothingComesBetweenTheChecksOfASaveAndItsVersion$'
mutate "a save ignores the lock" internal/officedocs/save.go \
  's.replace("if held != \"\" \x26\x26 in.Lock != held {", "if false \x26\x26 in.Lock != held {")' $app -run '^(TestASaveUnderAnotherLockIsRefusedWithTheLockThatHolds|TestASaveIsDecidedAgainAfterItsBody)$'
mutate "a save goes over a change from outside" internal/officedocs/save.go \
  's.replace("if in.LoadedStamp != current {", "if false \x26\x26 in.LoadedStamp != current {")' $app -run '^(TestASaveOverAChangeFromOutsideAsksThePeople|TestTwoSavesOfOneVersionAtOnceDoNotBothGoThrough)$'
mutate "a save overwrites without a lock that holds" internal/officedocs/save.go \
  's.replace("if in.LoadedStamp == \"\" \x26\x26 held != \"\" {", "if in.LoadedStamp == \"\" {")' $office -run '^TestASaveMeetsTheLockAndTheVersionThatHold$'
mutate "anyone ends the session of a file" internal/officedocs/save.go \
  's.replace("permissions.RestrictionManage, uuid.Nil); err != nil {", "permissions.RestrictionManage, uuid.Nil); err != nil \x26\x26 false {")' $app -run '^TestOnlySomeoneWhoDecidesWhoReachesThePageEndsASession$'
mutate "a file past the upload limit is handed out" internal/officedocs/files.go \
  's.replace("if call.file.Size > limit {", "if false \x26\x26 call.file.Size > limit {")' $app -run '^TestAFilePastTheUploadLimitIsNeitherSavedNorHandedOut$'
mutate "the engine is told that a token to view may write" internal/officedocs/files.go \
  's.replace("if call.token.mode == ModeEdit {", "if call.token.mode != \"\" {")' $app -run '^TestATokenToViewNeverChangesTheFile$'
mutate "an old proof is taken" internal/officedocs/proof.go \
  's.replace("at.Before(now.Add(-maxProofAge)) || ", "")' $office -run '^TestAProofIsTakenOnlyAroundItsMoment$'
mutate "a proof of the future is taken" internal/officedocs/proof.go \
  's.replace(" || at.After(now.Add(maxProofAhead))", "")' $office -run '^TestAProofIsTakenOnlyAroundItsMoment$'
mutate "any signature is a proof" internal/officedocs/proof.go \
  's.replace("digest[:], signature) == nil", "digest[:], signature) != errNoProof")' $office -run '^TestACallSignedForSomethingElseIsNotProved$'
mutate "the address is signed as it is written" internal/officedocs/proof.go \
  's.replace("[]byte(strings.ToUpper(address))", "[]byte(strings.TrimSpace(address))")' $office -run '^TestTheSignedBytesAreThoseOfTheProtocol$'
mutate "the present key of the engine does not count" internal/officedocs/proof.go \
  's.replace("return verifies(k.current, call.digest, call.proof) ||\n\t\t", "return ")' $office -run '^TestWhileKeysChangeEitherSideMayBeOneKeyBehind$'
mutate "a proof with the key before does not count" internal/officedocs/proof.go \
  's.replace("\t\tverifies(k.current, call.digest, call.oldProof) ||\n", "")' $office -run '^TestWhileKeysChangeEitherSideMayBeOneKeyBehind$'
mutate "the key before the present one does not count" internal/officedocs/proof.go \
  's.replace("call.oldProof) ||\n\t\tverifies(k.previous, call.digest, call.proof)", "call.oldProof)")' $office -run '^TestWhileKeysChangeEitherSideMayBeOneKeyBehind$'
mutate "a discovery of any size is taken" internal/officedocs/discovery.go \
  's.replace("if len(body) > maxDiscoveryBytes {", "if false \x26\x26 len(body) > maxDiscoveryBytes {")' $office -run '^TestADiscoveryThatCannotBeTrustedIsRefused$'
mutate "a small key proves calls" internal/officedocs/discovery.go \
  's.replace("key.N.BitLen() < minProofKeyBits || ", "")' $office -run '^TestADiscoveryThatCannotBeTrustedIsRefused$'
mutate "an exponent of one proves calls" internal/officedocs/discovery.go \
  's.replace("exp.Int64() < 3 || ", "")' $office -run '^TestADiscoveryThatCannotBeTrustedIsRefused$'
mutate "a page of the engine off the paths of the relay is offered" internal/officedocs/discovery.go \
  's.replace("err == nil \x26\x26 relayPaths.MatchString(u.EscapedPath())", "err == nil")' $office -run '^TestAPageOutsideThePathsOfTheRelayIsNotOffered$'
mutate "a discovery is followed elsewhere" internal/officedocs/wopi.go \
  's.replace("return http.ErrUseLastResponse", "return nil")' $office -run '^TestADiscoveryThatCannotBeTrustedIsRefused$'
mutate "an engine without a key keeps the one it had" internal/officedocs/wopi.go \
  's.replace("if errors.Is(err, errNoProofKey) {", "if false \x26\x26 errors.Is(err, errNoProofKey) {")' $office -run '^TestAnEngineThatIsAwayKeepsItsKeysAndOneWithoutAKeyLosesThem$'
mutate "a call outside the files is proved" internal/officedocs/wopi.go \
  's.replace("if !strings.HasPrefix(call.RequestURI, FilesPath) {", "if false \x26\x26 !strings.HasPrefix(call.RequestURI, FilesPath) {")' $office -run '^TestAnAddressOutsideTheFilesIsNotProved$'
mutate "a call passes once the keys of the engine are known" internal/officedocs/wopi.go \
  's.replace("if known != nil \x26\x26 known.keys.proves(signed) {", "if known != nil {")' $office -run '^TestACallSignedForSomethingElseIsNotProved$'
mutate "a call passes once the keys were fetched again" internal/officedocs/wopi.go \
  's.replace("if !fresh.keys.proves(signed) {", "if false \x26\x26 !fresh.keys.proves(signed) {")' $office -run '^TestACallSignedForSomethingElseIsNotProved$'
mutate "every wrong proof asks the engine for its keys" internal/officedocs/wopi.go \
  's.replace("if time.Since(w.refetchedAt) < refetchEvery {", "if false \x26\x26 time.Since(w.refetchedAt) < refetchEvery {")' $office -run '^TestWrongProofsAskTheEngineForItsKeysAtMostOnceInAWhile$'
mutate "a call that waited fetches the keys once more" internal/officedocs/wopi.go \
  's.replace("found != nil \x26\x26 found != known {", "false \x26\x26 found != nil \x26\x26 found != known {")' $office -run '^TestACallThatWaitedForTheKeysUsesThoseAnotherCallFetched$'
mutate "a fetch of the keys ends with its call" internal/officedocs/wopi.go \
  's.replace("w.fetch(context.WithoutCancel(ctx))", "w.fetch(ctx)")' $office -run '^TestAFetchOfTheKeysOutlivesTheCallThatStartedIt$'
mutate "a reader of a controlled page opens a version that is not approved" internal/attachments/stored.go \
  's.replace("if pinnedVersion \x26\x26 number != a.Version {", "if false \x26\x26 pinnedVersion \x26\x26 number != a.Version {")' $app -run '^TestAReaderOfAControlledPageOpensOnlyTheApprovedVersion$'
mutate "two saves of one version both see it as the newest" internal/attachments/stored.go \
  's.replace("SELECT 1 FROM attachments WHERE id = $1 FOR NO KEY UPDATE", "SELECT 1 FROM attachments WHERE id = $1")' $app -run '^TestTwoSavesOfOneVersionAtOnceDoNotBothGoThrough$'
mutate "a refused save leaves its bytes behind" internal/attachments/stored.go \
  's.replace("return StoredVersion{}, errors.Join(err, storage.QueueRolledBack(ctx, s.pool, []string{in.key}))", "return StoredVersion{}, err")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a save holds on to the login of someone else" internal/identity/identity.go \
  's.replace("WHERE s.id = $1 AND s.user_id = $2 AND NOT s.needs_second_factor AND u.status = $3 AND", "WHERE s.id = $1 AND $2::uuid IS NOT NULL AND NOT s.needs_second_factor AND u.status = $3 AND")' $app -run '^TestAnAPITokenOpensNoFileInTheEngine$'
mutate "a save goes on when its login asks a second factor" internal/identity/identity.go \
  's.replace("s.user_id = $2 AND NOT s.needs_second_factor AND u.status = $3 AND", "s.user_id = $2 AND u.status = $3 AND")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a save goes on when its account is shut" internal/identity/identity.go \
  's.replace("NOT s.needs_second_factor AND u.status = $3 AND", "NOT s.needs_second_factor AND $3::text IS NOT NULL AND")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a save goes on past the limit of its login" internal/identity/identity.go \
  's.replace("\tif s.pastAbsoluteLimit(now, created, expires) || !now.Before(lastSeen.Add(s.idleLimit(ctx, q))) {", "\tif !now.Before(lastSeen.Add(s.idleLimit(ctx, q))) {")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a logout comes between the check of a save and its version" internal/identity/identity.go \
  's.replace("\n\t\tFOR KEY SHARE OF s`", "`")' $app -run '^TestNothingComesBetweenTheChecksOfASaveAndItsVersion$'
mutate "the listener of the engine answers without an engine" internal/httpapi/engine_listener.go \
  's.replace("if s.deps.Office == nil || !s.deps.Office.HasEngine() {", "if s.deps.Office == nil {")' $app -run '^TestTheEngineListenerAnswersNothingWhileNoEngineIsInForce$'
mutate "a route of the engine checks no call" internal/httpapi/server.go \
  's.replace("return s.requireEngineCall(h)", "return h")' $app -run '^TestEveryRouteOfTheEngineTakesOnlyItsCalls$'
mutate "a call with two tokens is taken by its first" internal/httpapi/engine_listener.go \
  's.replace("len(tokens) == 1 {", "len(tokens) > 0 {")' $app -run '^TestAStrangerCannotMakeKenwerkCallTheEngine$'
mutate "the engine saves during maintenance" internal/httpapi/engine_listener.go \
  's.replace("\t\twithPermissionMemo,\n\t\ts.withMaintenance,\n", "\t\twithPermissionMemo,\n")' $app -run '^TestMaintenanceHoldsSavesAndLetsReading$'
mutate "the listener of the engine may be on every address" internal/config/config.go \
  's.replace("ip.Unmap().WithZone(\"\").IsUnspecified()", "ip.IsMulticast()")' ./internal/config/ -run '^TestTheListenerOfTheOfficeEngineNamesOneAddress$'
mutate "the listener of the engine may be on every address written as IPv6" internal/config/config.go \
  's.replace("ip.Unmap().WithZone(\"\").IsUnspecified()", "ip.WithZone(\"\").IsUnspecified()")' ./internal/config/ -run '^TestTheListenerOfTheOfficeEngineNamesOneAddress$'
mutate "the listener of the engine needs no host" internal/config/config.go \
  's.replace("if host == \"\" || (err == nil", "if (err == nil")' ./internal/config/ -run '^TestTheListenerOfTheOfficeEngineNamesOneAddress$'
mutate "the listener of the engine leaves out the host it is given" internal/app/engine_listener.go \
  's.replace("newEngineListener(a.cfg.WOPIAddr, ", "newEngineListener(\"127.0.0.1\"+a.cfg.WOPIAddr[len(\"127.0.0.2\"):], ")' $app -run '^TestTheEngineListenerIsReachedOnlyAtItsOwnAddress$'
mutate "a save goes on past the idle limit of its login" internal/identity/identity.go \
  's.replace(" || !now.Before(lastSeen.Add(s.idleLimit(ctx, q))) {", " {")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a save waits for a second connection to read the idle limit" internal/identity/identity.go \
  's.replace("s.idleLimit(ctx, q)", "s.idleLimit(ctx, s.pool)")' $app -run '^TestASaveNeedsNoSecondConnection$'
mutate "a save goes on after its account ended" internal/identity/identity.go \
  's.replace("u.status = $3 AND (u.expires_at IS NULL OR u.expires_at > now())\n\t\tFOR KEY SHARE", "u.status = $3\n\t\tFOR KEY SHARE")' $app -run '^TestASaveIsDecidedAgainAfterItsBody$'
mutate "a zone hides that the listener of the engine is on every address" internal/config/config.go \
  's.replace("ip.Unmap().WithZone(\"\").IsUnspecified()", "ip.Unmap().IsUnspecified()")' ./internal/config/ -run '^TestTheListenerOfTheOfficeEngineNamesOneAddress$'
mutate "a host name puts the listener of the engine on every address" internal/app/engine_listener.go \
  's.replace("!ok || at.IP.IsUnspecified() {", "!ok || at == nil {")' $app -run '^TestTheEngineListenerNeverOpensOnEveryAddress$'
mutate "a listener of the engine that cannot open is given up" internal/app/engine_listener.go \
  's.replace("\t\twait = min(2*wait, l.lastRetry)\n", "\t\treturn\n")' $app -run '^(TestTheEngineListenerOpensOnceItsPortIsFree|TestTheEngineListenerOpensAgainAfterItBroke)$'
mutate "the tries of the listener of the engine come no further apart" internal/app/engine_listener.go \
  's.replace("wait = min(2*wait, l.lastRetry)", "wait = l.firstRetry")' $app -run '^TestTheTriesOfTheEngineListenerComeFurtherApartUpToALimit$'
mutate "the listener of the engine says it is open before it is" internal/app/engine_listener.go \
  's.replace("\tln, err := l.listen(l.address)\n", "\tl.up.Store(true)\n\tln, err := l.listen(l.address)\n")' $app -run '^(TestTheEngineListenerOpensOnceItsPortIsFree|TestAnAdministratorSeesThatTheEngineCannotReachTheNode)$'
mutate "the listener of the engine says it is open after it closed" internal/app/engine_listener.go \
  's.replace("\tdefer l.up.Store(false)\n", "")' $app -run '^(TestTheEngineListenerOpensOnceItsPortIsFree|TestTheEngineListenerOpensAgainAfterItBroke)$'
mutate "a probe is told of the listener of the engine without an engine" internal/app/health.go \
  's.replace("if a.office.HasEngine() \x26\x26 a.EngineListenerState()", "if a.EngineListenerState()")' $app -run '^TestAnAdministratorSeesThatTheEngineCannotReachTheNode$'
mutate "a probe is not told that the engine cannot reach a node" internal/app/health.go \
  's.replace("a.EngineListenerState() == engineListenerDown", "a.EngineListenerState() == engineListenerOff")' $app -run '^TestAnAdministratorSeesThatTheEngineCannotReachTheNode$'
mutate "the listener of the engine waits for headers without end" internal/app/engine_listener.go \
  's.replace("ReadHeaderTimeout: 10 * time.Second", "ReadHeaderTimeout: 0")' $app -run '^TestTheEngineListenerWaitsForNobodyWithoutEnd$'
mutate "the listener of the engine waits for a call without end" internal/app/engine_listener.go \
  's.replace("ReadTimeout:       60 * time.Second", "ReadTimeout:       0")' $app -run '^TestTheEngineListenerWaitsForNobodyWithoutEnd$'
mutate "the listener of the engine answers without end" internal/app/engine_listener.go \
  's.replace("WriteTimeout:      120 * time.Second", "WriteTimeout:      0")' $app -run '^TestTheEngineListenerWaitsForNobodyWithoutEnd$'
mutate "the listener of the engine keeps an unused connection" internal/app/engine_listener.go \
  's.replace("IdleTimeout:       120 * time.Second", "IdleTimeout:       0")' $app -run '^TestTheEngineListenerWaitsForNobodyWithoutEnd$'
mutate "a caller of the engine's listener names its own address" internal/httpapi/engine_listener.go \
  's.replace("withClientIP(nil)", "withClientIP(s.deps.Config.TrustedProxies)")' $app -run '^TestACallOfTheEngineIsRecordedUnderTheAddressItCameFrom$'
mutate "the refusals of one person hide those of another" internal/officedocs/refusals.go \
  's.replace("s.refusals.take(c.caller.UserID, time.Now())", "s.refusals.take(uuid.Max, time.Now())")' $app -run '^TestTheRefusalsOfOnePersonHideNobodyElse$'
mutate "nobody hears how many refusals the audit log left out" internal/officedocs/refusals.go \
  's.replace("s.recordLeftOut(last, s.refusals.close())", "s.recordLeftOut(last, s.refusals.leftOut(time.Now()))")' $app -run '^TestTheRefusalsOfOnePersonHideNobodyElse$'
mutate "a new minute forgets the refusals that were left out" internal/officedocs/refusals.go \
  's.replace("b.over[person] += n - b.max", "b.over[person] = 0")' $office -run '^TestWhatTheAuditLogLeavesOutIsCountedOncePerPerson$'
mutate "the log does not say whose call was left out" internal/officedocs/refusals.go \
  's.replace("\"user_id\", c.caller.UserID, \"attachment_id\", c.attachmentID, ", "")' $app -run '^TestTheRefusalsOfOnePersonHideNobodyElse$'
mutate "a refusal does not say which name was tried" internal/officedocs/refusals.go \
  's.replace("\"reason\": r.Reason, \"file\": file}", "\"reason\": r.Reason, \"file\": \"\"}")' $app -run '^TestARefusedCallIsRecordedWithTheNameItTried$'
mutate "the name a refused call tried is kept as it came" internal/officedocs/refusals.go \
  's.replace("escaped := url.PathEscape(name[:min(len(name), maxTriedName)])", "escaped := url.PathEscape(\"\") + name")' $office -run '^TestATriedNameIsKeptShortAndPlain$'
mutate "the files of the engine take the places of people who save" internal/httpapi/admission.go \
  's.replace("\t\tif strings.HasSuffix(r.URL.Path, engineContents) {", "\t\tif false \x26\x26 strings.HasSuffix(r.URL.Path, engineContents) {")' ./internal/httpapi/ -run '^TestTheFilesOfTheEngineTakeNoPlaceOfThePeopleWhoSave$'
mutate "the listener of the engine uses the places of people" internal/httpapi/engine_listener.go \
  's.replace("s.admission.engineMiddleware", "s.admission.middleware")' $app -run '^TestASlowSaveOfTheEngineHoldsAPlaceOfItsOwn$'
mutate "the engine saves an empty file" internal/officedocs/save.go \
  's.replace("if _, err := r.Peek(1); errors.Is(err, io.EOF) {", "if _, err := r.Peek(1); false \x26\x26 errors.Is(err, io.EOF) {")' $app -run '^TestASaveOfNoBytesIsRefused$'
mutate "a save goes on without the rest of its file" internal/httpapi/engine_listener.go \
  's.replace("officedocs.SaveRequest{Body: r.Body,", "officedocs.SaveRequest{Body: io.LimitReader(r.Body, 100),")' $app -run '^TestASaveThatBreaksOffMakesNoVersion$'
mutate "a lock nobody can release holds the next person up" internal/officedocs/tokens.go \
  's.replace("AND lock_value IS NOT NULL AND NOT EXISTS (", "AND lock_value IS NULL AND NOT EXISTS (")' $app -run '^TestALockNobodyCanReleaseIsGoneWhenTheFileOpensAgain$'
mutate "whoever opens a file takes its lock away" internal/officedocs/tokens.go \
  's.replace("t.mode = \x27edit\x27 AND t.expires_at > now())", "t.mode = \x27edit\x27 AND t.expires_at IS NULL)")' $app -run '^TestALockNobodyCanReleaseIsGoneWhenTheFileOpensAgain$'
mutate "a token that expired keeps the lock of the engine" internal/officedocs/tokens.go \
  's.replace("t.mode = \x27edit\x27 AND t.expires_at > now())", "t.mode = \x27edit\x27)")' $app -run '^TestALockNobodyCanReleaseIsGoneWhenTheFileOpensAgain$'
mutate "a login that ended keeps the lock of the engine" internal/officedocs/tokens.go \
  's.replace("FROM office_tokens t JOIN sessions s ON s.id = t.session_id\n\t\t\tWHERE t.attachment_id", "FROM office_tokens t\n\t\t\tWHERE t.attachment_id")' $app -run '^TestOnlyATokenThatCanReleaseTheLockKeepsIt$'
mutate "a token to view keeps the lock of the engine" internal/officedocs/tokens.go \
  's.replace(" AND t.mode = \x27edit\x27 AND t.expires_at", " AND t.expires_at")' $app -run '^TestOnlyATokenThatCanReleaseTheLockKeepsIt$'
mutate "the lock goes while the engine may still save for who left" internal/officedocs/tokens.go \
  's.replace(" AND t.mode = \x27edit\x27 AND t.expires_at", " AND t.mode = \x27edit\x27 AND NOT t.closing AND t.expires_at")' $app -run '^TestOnlyATokenThatCanReleaseTheLockKeepsIt$'
mutate "calls without a token fill the log of the server" internal/officedocs/refusals.go \
  's.replace("if c.caller.UserID != uuid.Nil || n == s.refusals.max+1 {", "if n > s.refusals.max {")' $app -run '^TestRefusedCallsCannotFillTheAuditLog$'
mutate "the log keeps one call of a known person past the limit" internal/officedocs/refusals.go \
  's.replace("if c.caller.UserID != uuid.Nil || n == s.refusals.max+1 {", "if n == s.refusals.max+1 {")' $app -run '^TestTheRefusalsOfOnePersonHideNobodyElse$'
mutate "the listener of the engine stops after the one for people" internal/app/app.go \
  's.replace("go func() { engineStopped <- stopEngineListener(shutdownCtx) }()", "go func() { _ = srv.Shutdown(shutdownCtx); engineStopped <- stopEngineListener(shutdownCtx) }()")' $app -run '^TestTheEngineListenerStopsBesideTheListenerForPeople$'
mutate "a call of an ended session refreshes the lock of the next" internal/officedocs/locks.go \
  's.replace("file_id = $2 AND lock_value = $3 AND lock_expires_at > now()`\n\treplaceLockSQL", "$2::uuid IS NOT NULL AND lock_value = $3 AND lock_expires_at > now()`\n\treplaceLockSQL")' $app -run '^TestACallFromBeforeTheEndOfASessionLeavesTheLockOfTheNextAlone$'
mutate "a call of an ended session replaces the lock of the next" internal/officedocs/locks.go \
  's.replace("file_id = $2 AND lock_value = $5", "$2::uuid IS NOT NULL AND lock_value = $5")' $app -run '^TestACallFromBeforeTheEndOfASessionLeavesTheLockOfTheNextAlone$'
mutate "a call of an ended session releases the lock of the next" internal/officedocs/locks.go \
  's.replace("file_id = $2 AND lock_value = $3 AND lock_expires_at > now()`\n\treadLockSQL", "$2::uuid IS NOT NULL AND lock_value = $3 AND lock_expires_at > now()`\n\treadLockSQL")' $app -run '^TestACallFromBeforeTheEndOfASessionLeavesTheLockOfTheNextAlone$'
mutate "a lock is replaced without naming the old one" internal/officedocs/locks.go \
  's.replace("if !validLock(old) {", "if false \x26\x26 !validLock(old) {")' $app -run '^TestWhatIsNoLockAndNoCallOfTheProtocolIsRefused$'
mutate "the engine has no time to save after its person left" internal/officedocs/tokens.go \
  's.replace("closingGrace = 2 * time.Minute", "closingGrace = 2 * time.Second")' $app -run '^TestTheEngineStillSavesShortlyAfterItsPersonLeft$'
mutate "a token of the engine goes on long after its person left" internal/officedocs/tokens.go \
  's.replace("closingGrace = 2 * time.Minute", "closingGrace = 20 * time.Minute")' $app -run '^TestTheEngineStillSavesShortlyAfterItsPersonLeft$'
mutate "an expired token of the engine is forgotten too soon" internal/officedocs/tokens.go \
  's.replace("expiredTokensKept = time.Hour", "expiredTokensKept = time.Minute")' $app -run '^TestTokensAndSessionsAreForgottenAfterTheirTime$'
mutate "expired tokens of the engine stay for ever" internal/officedocs/tokens.go \
  's.replace("DELETE FROM office_tokens WHERE expires_at <", "DELETE FROM office_tokens WHERE false AND expires_at <")' $app -run '^TestTokensAndSessionsAreForgottenAfterTheirTime$'
mutate "the session of a file is forgotten while a token may still use it" internal/officedocs/tokens.go \
  's.replace("sessionsKept = tokenLife + time.Hour", "sessionsKept = tokenLife")' $app -run '^TestTokensAndSessionsAreForgottenAfterTheirTime$'
mutate "sessions of files stay for ever" internal/officedocs/tokens.go \
  's.replace("DELETE FROM office_sessions WHERE opened_at <", "DELETE FROM office_sessions WHERE false AND opened_at <")' $app -run '^TestTokensAndSessionsAreForgottenAfterTheirTime$'

# Wave CI2a, after the second look: a call is asked about before it is sent again, the locks of a run come first, the clean-up goes on, and a site is given its rest.
mutate "a call is sent again without asking whether it is still wanted" internal/confluenceapi/client.go \
  's.replace("if attempt == 0 || c.beforeRetry == nil {", "if true {")' ./internal/confluenceapi/ -run '^TestTheClientStopsBeforeARetryWhenItsCallerNoLongerWantsTheCall$'
mutate "the first call is asked about too" internal/confluenceapi/client.go \
  's.replace("if attempt == 0 || c.beforeRetry == nil {", "if c.beforeRetry == nil {")' ./internal/confluenceapi/ -run '^TestTheClientDoesNotAskItsCallerBeforeTheFirstCall$'
mutate "the read is not asked whether its connection lives before it sends a call again" internal/exchange/confluence_site_read.go \
  's.replace("client.BeforeRetry(r.stillWanted)", "client.BeforeRetry(nil)")' $app -run '^TestAReadThatIsPausedByTheSiteStopsWhenItsConnectionIsRemovedMeanwhile$'
mutate "the removal of a connection does not lock the run first" internal/exchange/confluence_connect.go \
  's.replace("`SELECT 1 FROM import_runs WHERE id = $1 FOR UPDATE`, id); err != nil {", "`SELECT 1 FROM import_runs WHERE id = $1`, id); err != nil {")' $app -run '^TestRemovingAConnectionLocksTheRunBeforeTheConnection$'
mutate "a retry of a read does not lock the run" internal/exchange/confluence_connect.go \
  's.replace("if locked, err := lockRun(ctx, tx, in.RunID, forWrite); err != nil || !locked {\n\t\treturn err\n\t}\n\tvar reading, goesOn bool", "var reading, goesOn bool")' $app -run '^(TestARetryOfAReadWaitsForTheLockOfItsRun|TestTwoRetriesOfAReadAtTheSameTimeQueueOneJob)$'
mutate "the clean-up stops at the first read it cannot end" internal/exchange/confluence_connect.go \
  's.replace("failed = append(failed, fmt.Errorf(\"ending the read of import %s past its day: %w\", id, err))", "return err")' $app -run '^TestTheCleanUpGoesOnWhenItCannotEndOneRead$'
mutate "the clean-up wipes no token when it cannot end a read" internal/exchange/confluence_connect.go \
  's.replace("overdueErr := s.failOverdueReads(ctx)", "if e := s.failOverdueReads(ctx); e != nil {\n\t\treturn e\n\t}\n\tvar overdueErr error")' $app -run '^TestTheCleanUpGoesOnWhenItCannotEndOneRead$'
mutate "the clean-up does not say that it could not end a read" internal/exchange/confluence_connect.go \
  's.replace("return errors.Join(overdueErr, err)", "_ = overdueErr; return err")' $app -run '^TestTheCleanUpGoesOnWhenItCannotEndOneRead$'
mutate "a read that a stopped worker left is taken up again at once" internal/exchange/confluence_connect.go \
  's.replace("importPayload{RunID: runID}, createdBy, resumeRest)", "importPayload{RunID: runID}, createdBy, 0)")' $app -run '^TestAReadThatAStoppedWorkerLeftIsTakenUpAgainAfterAWhile$'
mutate "a site that asks for pauses uses up the tries of a stopped worker" internal/exchange/confluence_connect.go \
  's.replace("return result, jobs.NotYetFor(siteRest)", "return result, err")' $app -run '^(TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests|TestTheRestsOfASiteDoNotUseUpTheTriesOfAStoppedWorker)$'
mutate "the rests of a site are not counted" internal/exchange/confluence_site_read.go \
  's.replace("\tr.st.SiteRests++\n", "")' $app -run '^TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests$'
mutate "a site is given one rest too many" internal/exchange/confluence_site_read.go \
  's.replace("if r.st.SiteRests > maxSiteRests {", "if r.st.SiteRests > maxSiteRests+1 {")' $app -run '^TestASiteThatKeepsAskingForPausesIsGivenItsRestAndTheReadEndsAfterAFewRests$'
mutate "a job queued for later is queued for now" internal/jobs/jobs.go \
  's.replace("err != nil || rest <= time.Second {", "err != nil || true {")' ./internal/jobs/ -run '^TestAJobQueuedForLaterIsNotTakenBeforeItsTime$'
mutate "a job queued for later is queued for a second" internal/jobs/jobs.go \
  's.replace(", (rest - time.Second).Seconds())", ", 0.0)")' ./internal/jobs/ -run '^TestAJobQueuedForLaterIsNotTakenBeforeItsTime$'
if [ -n "${MUTATION_APPLY_ONLY:-}" ]; then
  read_changed_mutations
  check_applies
  if [ "$survived" -gt 0 ]; then
    echo "$survived of $ran mutation(s) no longer apply"
    exit 1
  fi
  if [ "$ran" -eq 0 ]; then
    echo "no mutation was checked for the changed paths or the share"
    exit 2
  fi
  echo "all $ran mutations still apply"
  exit 0
fi
finish_mutations
if [ "$survived" -gt 0 ]; then
  echo "$survived mutation(s) were not caught"
  exit 1
fi
# Nothing run is not a pass: say so, so a builder never reads it as one.
if [ "$ran" -eq 0 ]; then
  echo "no mutation ran for the changed paths or the share"
  exit 2
fi
echo "all mutations were caught ($ran run)"
