"""Run an ED2K package through the pinned Flowpan host in an isolated container."""

from http.cookiejar import CookieJar
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.request import HTTPCookieProcessor, Request, build_opener
import zipfile


def docker(*args):
    return subprocess.run(["docker", *map(str, args)], check=True, text=True,
                          encoding="utf-8", errors="replace",
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout.strip()


def request(opener, base_url, path, method="GET", body=None, content_type="application/json"):
    headers = {"Content-Type": content_type} if content_type else {}
    if method != "GET":
        cookie_processor = next(
            handler for handler in opener.handlers if isinstance(handler, HTTPCookieProcessor)
        )
        headers["X-Flowpan-CSRF"] = next(
            (cookie.value for cookie in cookie_processor.cookiejar if cookie.name == "flowpan_csrf"), ""
        )
    payload = body if isinstance(body, bytes) else (
        json.dumps(body, ensure_ascii=False).encode("utf-8") if body is not None else None
    )
    req = Request(base_url + path, data=payload, headers=headers, method=method)
    try:
        with opener.open(req, timeout=15) as response:
            raw = response.read()
            return response.status, json.loads(raw) if raw else {}
    except HTTPError as error:
        raw = error.read()
        try:
            result = json.loads(raw) if raw else {}
        except json.JSONDecodeError:
            result = {"message": raw.decode("utf-8", "replace")}
        return error.code, result


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def wait_task(opener, base_url, task_id):
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        status, result = request(opener, base_url, "/api/plugins/v1/tasks/" + task_id)
        if status != 200 or result.get("code") != 200:
            raise RuntimeError("plugin task query failed: " + str(result))
        task = result.get("data") or {}
        if task.get("status") not in {"queued", "running", "pending"}:
            return task
        time.sleep(0.25)
    raise RuntimeError("plugin task did not finish in time")


def main():
    package = Path(os.environ["FLOWPAN_PLUGIN_ZIP"]).resolve()
    baseline_path = Path(os.environ["FLOWPAN_BASELINE"]).resolve()
    image_id = os.environ["FLOWPAN_IMAGE_ID"]
    baseline = json.loads(baseline_path.read_text(encoding="utf-8"))
    require(image_id == baseline["image_id"], "workflow image does not match the pinned baseline")
    require(docker("image", "inspect", image_id, "--format", "{{.Id}}") == image_id,
            "pinned host image is unavailable")
    with zipfile.ZipFile(package) as archive:
        manifest = json.loads(archive.read("manifest.json"))
    require((manifest["id"], manifest["version"]) == ("ed2k", "1.0.4"),
            "unexpected candidate plugin identity")

    container_name = "flowpan-ed2k-verify-" + str(os.getpid())
    with tempfile.TemporaryDirectory(prefix="flowpan-ed2k-verify-") as temp_dir:
        config_dir = Path(temp_dir) / "config"
        config_dir.mkdir()
        started = False
        workflow_succeeded = False
        try:
            docker("run", "-d", "--pull=never", "--name", container_name,
                   "--platform", baseline["platform"], "--publish", "127.0.0.1::8080",
                   "--mount", f"type=bind,source={config_dir},target=/config", image_id)
            started = True
            inspected = json.loads(docker("inspect", container_name))[0]
            host_port = inspected["NetworkSettings"]["Ports"]["8080/tcp"][0]["HostPort"]
            base_url = "http://127.0.0.1:" + host_port
            opener = build_opener(HTTPCookieProcessor(CookieJar()))

            deadline = time.monotonic() + 60
            while True:
                try:
                    status, _ = request(opener, base_url, "/api/auth/status")
                    if status == 200:
                        break
                except (URLError, TimeoutError, OSError):
                    pass
                if time.monotonic() >= deadline:
                    raise RuntimeError("pinned host did not become ready")
                time.sleep(0.5)

            status, result = request(opener, base_url, "/api/auth/setup", "POST",
                                     {"username": "plugin-test", "password": "ed2k-workflow-only"})
            require(status == 200 and result.get("code") == 200, "isolated host setup failed")

            status, result = request(opener, base_url, "/api/plugins/v1/market/import", "POST",
                                     package.read_bytes(), "application/zip")
            require(status == 200 and result.get("code") == 200,
                    "candidate package import failed: " + str(result))

            status, result = request(opener, base_url, "/api/plugins/v1/market")
            require(status == 200 and result.get("code") == 200, "plugin market query failed")
            data = result.get("data") or {}
            installations = data.get("installations") or []
            installation = next((item for item in installations if item.get("plugin_id") == "ed2k"), None)
            require(installation is not None, "imported ED2K plugin was not installed")

            if not installation.get("enabled"):
                status, result = request(opener, base_url, "/api/plugins/v1/market/ed2k/enabled", "POST",
                                         {"enabled": True})
                require(status == 200 and result.get("code") == 200,
                        "ED2K plugin could not be enabled: " + str(result))

            status, result = request(opener, base_url, "/api/plugins/v1/ed2k")
            require(status == 200 and result.get("code") == 200,
                    "enabled ED2K plugin detail could not be read")
            details = result.get("data") or {}
            require(details.get("definition", {}).get("version") == "1.0.4",
                    "host did not load ED2K 1.0.4")

            status, result = request(opener, base_url, "/api/plugins/v1/ed2k/actions/list", "POST",
                                     {"input": {"offset": 0, "limit": 20}})
            require(status in {200, 202} and result.get("code") == 200,
                    "ED2K management query action failed: " + str(result))
            list_task_id = (result.get("data") or {}).get("task_id")
            require(list_task_id, "ED2K list action did not create a task")
            list_task = wait_task(opener, base_url, list_task_id)
            require(list_task.get("status") in {"failed", "error"}
                    and "未授权" in list_task.get("message", ""),
                    "ED2K list did not reject an unauthorized account: " + str(list_task))

            status, result = request(opener, base_url, "/api/plugins/v1/ed2k/actions/generate", "POST",
                                     {"input": {"account": "missing-test-account", "ids": ["missing-file"]}})
            require(status in {200, 202} and result.get("code") == 200,
                    "ED2K invalid-account action was not queued: " + str(result))
            invalid_task_id = (result.get("data") or {}).get("task_id")
            require(invalid_task_id, "ED2K invalid-account action did not create a task")
            invalid_task = wait_task(opener, base_url, invalid_task_id)
            require(invalid_task.get("status") in {"failed", "error"},
                    "ED2K generation accepted a nonexistent account: " + str(invalid_task))

            workflow_succeeded = True
            print("ED2K_WORKFLOW_OK import=PASS enable=PASS detail=PASS unauthorized-query=REJECTED invalid-account=REJECTED")
        except Exception as error:
            if started and not workflow_succeeded:
                logs = subprocess.run(["docker", "logs", container_name], text=True,
                                      encoding="utf-8", errors="replace", stdout=subprocess.PIPE,
                                      stderr=subprocess.STDOUT, check=False).stdout
                raise RuntimeError(str(error) + "\nPinned host logs:\n" + logs[-5000:]) from error
            raise
        finally:
            if started:
                subprocess.run(["docker", "rm", "-f", container_name], check=False,
                               stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


if __name__ == "__main__":
    main()
