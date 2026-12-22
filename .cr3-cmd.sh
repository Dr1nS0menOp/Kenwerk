gofmt -l internal cmd
go test ./internal/app -run 'Live|Automatic|Thinning|TwoNodes|QuietTime|Suggestion|TaskKeeps|NewMention|LastWriter|OlderNode|MadeAnotherWay|SharedDraftAfter|WatchersHear|TurningAPage|AChange|SpaceSays|PublicSite|SharedDraft' -count=1 2>&1 | grep -vE '^(time=|\{"time)' | grep -E -- '--- FAIL|^FAIL|^ok|_test\.go:[0-9]+|^panic' | head -40
MUTATION_APPLY_ONLY=1 MUTATION_BUILD_CHANGED=$(mktemp) bash scripts/mutation-check.sh 2>&1 | tail -15
