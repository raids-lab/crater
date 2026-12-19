#!/usr/bin/env bash
# Run authentication tests without loading developer credentials or connecting to
# the cluster database. A Go overlay changes only configuration loading in the
# test build; authentication code is unchanged.
set -euo pipefail

backend_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
python3 - "$backend_dir" "$@" <<'PY'
import json
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(sys.argv[1])
replacements = {
    "pkg/config/config.go": (
        "config = initConfig()", "config = &Config{}"
    ),
}

with tempfile.TemporaryDirectory(prefix="crater-auth-") as directory:
    temporary = Path(directory)
    overlay = {}
    for relative, (before, after) in replacements.items():
        original = root / relative
        source = original.read_text()
        if source.count(before) != 1:
            raise SystemExit(f"Test isolation needs updating: {relative}")
        replacement = temporary / original.name
        replacement.write_text(source.replace(before, after, 1))
        overlay[str(original)] = str(replacement)
    manifest = temporary / "overlay.json"
    manifest.write_text(json.dumps({"Replace": overlay}))
    result = subprocess.run([
        "go", "test", "-overlay", str(manifest),
        "./pkg/config", "./pkg/alert", "./internal/service", "./internal/util",
        "./internal/middleware", "./internal/handler", "./internal/storage",
        "./internal/handler/tensorboard", "./internal/bizerr", "./internal/resputil",
        "./cmd/gorm-gen/models",
        "-run", "^Test(Authentication|StorageAuthentication|AuthorizeIngress|TokenSecretConfiguration|UserFields|UserLastLogin|UserJobCapabilities|UserJobSysAdmin|AdminUserContainerPermissionAPI|AdminUpdateUserAttributes|Wrap|HandleError|Success)",
        "-count=1", "-timeout=60s", "-v",
    ] + sys.argv[2:], cwd=root)
    sys.exit(result.returncode)
PY
