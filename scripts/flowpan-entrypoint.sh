#!/bin/sh
set -eu

image_bin="/usr/local/lib/flowpan/flowpan-image"
bin="/usr/local/bin/flowpan"
marker="/config/updates/last_backup.txt"
runtime_state="/config/updates/runtime"
active="$runtime_state/active"
image_marker="$runtime_state/image-version"

prepare_runtime_update() {
  mkdir -p "$runtime_state"
  image_version="$($image_bin version 2>/dev/null || true)"
  previous_version=""
  if [ -f "$image_marker" ]; then
    previous_version="$(cat "$image_marker" 2>/dev/null || true)"
  fi
  if [ -z "$previous_version" ] || [ "$previous_version" != "$image_version" ]; then
    if [ -d "$active" ]; then
      retired="$runtime_state/retired-$(date +%Y%m%d-%H%M%S)"
      mv "$active" "$retired"
      echo "[system][update] image changed, retired persisted soft update: $retired" >&2
    fi
    rm -f "$marker"
  fi
  printf '%s\n' "$image_version" > "$image_marker.tmp"
  mv "$image_marker.tmp" "$image_marker"

  cp "$image_bin" "$bin"
  chmod +x "$bin"
  if [ -d "$active/web" ]; then
    cp -a "$active/web/." /app/web/
  fi
  for candidate in "$active/flowpan" "$active/bin/flowpan"; do
    if [ -f "$candidate" ]; then
      cp "$candidate" "$bin"
      chmod +x "$bin"
      echo "[system][update] restored persisted soft update: $candidate" >&2
      break
    fi
  done
}

restore_binary() {
  backup_dir=""
  if [ -f "$marker" ]; then
    backup_dir="$(cat "$marker" 2>/dev/null || true)"
  fi
  if [ -n "$backup_dir" ] && [ -x "$backup_dir/flowpan" ]; then
    echo "[system][update] current binary selfcheck failed, restoring backup: $backup_dir/flowpan" >&2
    cp "$backup_dir/flowpan" "$bin"
    chmod +x "$bin"
    return 0
  fi
  return 1
}

prepare_runtime_update

if ! "$bin" doctor-sqlite >/tmp/flowpan-doctor.log 2>&1; then
  if [ -d "$active" ]; then
    failed="$runtime_state/failed-$(date +%Y%m%d-%H%M%S)"
    mv "$active" "$failed"
    echo "[system][update] persisted soft update failed selfcheck, disabled: $failed" >&2
  fi
  if restore_binary; then
    "$bin" doctor-sqlite >/tmp/flowpan-doctor.log 2>&1 || {
      cat /tmp/flowpan-doctor.log >&2 || true
      exit 1
    }
  else
    cat /tmp/flowpan-doctor.log >&2 || true
    exit 1
  fi
fi

exec "$bin" "$@"
