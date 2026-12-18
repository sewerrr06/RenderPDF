"""Exercise a fresh disposable workspace in local Compose only."""
from concurrent.futures import ThreadPoolExecutor
import subprocess
import uuid
from smoke import ROOT, call, login, poll

owner = login()
name = "isolation-" + uuid.uuid4().hex
tenant = call("/api/v1/workspaces", {"name": name, "monthly_limit": 103}, headers=owner)
workspace = str(uuid.UUID(tenant["workspace_id"]))
try:
    auth = call("/api/v1/login", {"workspace_id": workspace, "password": tenant["password"]})
    member = {"Authorization": "Bearer " + auth["token"]}
    call("/api/v1/workspaces", {}, headers=member, code=403)
    home = call("/api/v1/templates", headers=owner)[0]["id"]
    assert len(call("/api/v1/templates", headers=member)) == 5
    call("/api/v1/templates/" + home, headers=member, code=404)
    call("/api/v1/templates/" + home + "/preview", {}, headers=member, code=404)
    assert call("/api/v1/templates/" + home + "/versions", headers=member) == []
    key = call("/api/v1/keys", {}, headers=member)
    call("/api/v1/keys/" + key["id"], method="DELETE", headers=owner, code=404)
    headers = {"X-API-Key": key["key"]}
    doc = {"engine": "typst", "content": "#let d = json(sys.inputs.data)\n#d.number", "data": {"number": 123}}
    jobs = call("/v1/batch/render", {"documents": [doc] * 100}, headers=headers, code=202)["job_ids"]
    assert len(set(jobs)) == 100
    other = call("/api/v1/keys", {}, headers=owner)
    try:
        call("/v1/jobs/" + jobs[0], headers={"X-API-Key": other["key"]}, code=404)
    finally:
        call("/api/v1/keys/" + other["id"], headers=owner, method="DELETE")

    def submit(_):
        try:
            call("/v1/render/typst", doc, headers=headers)
            return 1
        except AssertionError as err:
            if err.args[0][1] != 429:
                raise
            return 0

    with ThreadPoolExecutor(12) as pool:
        assert sum(pool.map(submit, range(12))) == 3
        list(pool.map(lambda j: poll(headers, j), jobs))
    usage = call("/api/v1/usage", headers=member)
    assert usage["used"] == usage["completed"] == 103 and usage["failed"] == 0
    call("/api/v1/keys/" + key["id"], headers=member, method="DELETE")
    print("Isolation OK. 100 distinct async PDFs downloaded. Exactly 3 of 12 concurrent renders admitted at remaining quota 3.")
finally:
    # Only delete the records created in this test, guarded by the UUID and unique name.
    sql = "BEGIN;\n"
    for table in ("api_keys", "templates", "render_jobs", "monthly_usage"):
        sql += f"DELETE FROM {table} WHERE workspace_id IN (SELECT id FROM workspaces WHERE id='{workspace}' AND name='{name}');\n"
    sql += f"DELETE FROM workspaces WHERE id='{workspace}' AND name='{name}'; COMMIT;"
    subprocess.run(["docker", "compose", "exec", "-T", "postgres", "psql", "-U", "renderpdf", "-v", "ON_ERROR_STOP=1"],
                   input=sql, text=True, cwd=ROOT, check=True, stdout=subprocess.DEVNULL)
