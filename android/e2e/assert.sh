#!/usr/bin/env bash
# Assertions on retained transcripts, kept apart so they can be run against any file without an emulator.

# True when the log file holds the app's refusal of a foreground service start from the background.
refusal_in() { grep -q 'foreground service start refused: ForegroundServiceStartNotAllowedException' "$1"; }

# A log read counts only when adb succeeded and the file holds logcat's own buffer header; an empty
# file from a failed read must never stand for "nothing was logged".
log_captured() { grep -q '^--------- beginning of' "$1"; }

# True only for a captured log that the grep read successfully and found without the refusal.
refusal_absent() { log_captured "$1" && { grep -q 'foreground service start refused: ForegroundServiceStartNotAllowedException' "$1"; [ $? -eq 1 ]; }; }
