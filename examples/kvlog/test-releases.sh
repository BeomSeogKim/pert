#!/bin/sh
# Run from a locked copy of the example with pert on PATH.
set -eu

KVLOG_REAL_XCRUN=$(command -v xcrun)
KVLOG_HARNESS="$(pwd)/release_harness.h"
shim=$(mktemp -d)
trap 'rm -rf "$shim"' EXIT
KVLOG_HOOKED="$shim/compiled-entry"
export KVLOG_REAL_XCRUN KVLOG_HARNESS KVLOG_HOOKED

# The stage-0 test runner generates and compiles entry.c. Inject counters
# while compiling that entry only, leaving the Pert test object intact.
cat > "$shim/xcrun" <<'SHIM'
#!/bin/sh
set -eu
case " $* " in
    " clang "*" -c entry.c -o entry.o ")
        "$KVLOG_REAL_XCRUN" "$@" -DKVLOG_FAIL_AT="$KVLOG_FAIL_AT" -include "$KVLOG_HARNESS"
        : > "$KVLOG_HOOKED"
        ;;
    *)  exec "$KVLOG_REAL_XCRUN" "$@" ;;
esac
SHIM
chmod +x "$shim/xcrun"

for config in debug release; do
    for fail_at in 0 1 2; do
        rm -f "$KVLOG_HOOKED"
        echo "Release counts for $config with failure at request $fail_at (0 means success)"
        PATH="$shim:$PATH" KVLOG_FAIL_AT="$fail_at" pert test --config "$config" \
            kvlog::store::log::release_on_success_or_allocation_failure
        if [ ! -f "$KVLOG_HOOKED" ]; then
            echo "The test runner did not compile the counting harness" >&2
            exit 1
        fi
    done
done
