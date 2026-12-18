"""Run cmd/bench against the local stack with a short-lived key."""
import os
import subprocess
import sys
from smoke import BASE, ROOT, call, login

admin = login()
key = call("/api/v1/keys", {}, headers=admin)
try:
    result = subprocess.run(
        ["go", "run", "./cmd/bench", "-url", BASE, *sys.argv[1:]],
        cwd=ROOT, env={**os.environ, "RENDERPDF_API_KEY": key["key"]},
    )
    sys.exit(result.returncode)
finally:
    call("/api/v1/keys/" + key["id"], method="DELETE", headers=admin)
