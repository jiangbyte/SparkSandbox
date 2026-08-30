"""编排辅助：脱敏、输出打包、测例展开、multipart 解析。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import json
import tempfile
import zipfile
from pathlib import Path
from typing import Any

from fastapi import HTTPException, Request
from starlette.datastructures import UploadFile

from spark_sandbox.engine.bundle import extract_case_bundle
from spark_sandbox.engine.file_store import FileStore
from spark_sandbox.engine.output_policy import apply_output_policy
from spark_sandbox.engine.sanitize import PathRedactor, sanitize_filename, sanitize_relative_path
from spark_sandbox.engine.upload_limits import ensure_upload_count, read_upload_capped
from spark_sandbox.languages import CommandSpec, LanguageSpec, LanguagesConfig


def single_language_config(
    lang: LanguageSpec,
    *,
    compile_spec: CommandSpec | None | object = ...,
) -> LanguagesConfig:
    """构造只含一种语言的覆盖表，避免每次请求附带全量 languages JSON。

    ``compile_spec`` 缺省保留原 compile；传 ``None`` 表示跳过编译（已有产物）。
    """
    compile_cmd: CommandSpec | None
    if compile_spec is ...:
        compile_cmd = lang.compile
    else:
        compile_cmd = compile_spec  # type: ignore[assignment]
    return LanguagesConfig(
        [
            LanguageSpec(
                id=lang.id,
                source_filename=lang.source_filename,
                exe_filename=lang.exe_filename,
                compile=compile_cmd,
                run=lang.run,
                label=lang.label,
                isolate_network=lang.isolate_network,
                default_variables=dict(lang.default_variables),
            )
        ]
    )


def make_redactor(config: Any, *extra_paths: str | Path) -> PathRedactor:
    """根据服务配置构造路径打码器。"""
    redactor = PathRedactor()
    redactor.add(config.workspace_root, "<workspace>")
    redactor.add(config.file_store_root, "<store>")
    redactor.add(config.compile_cache_root, "<ccache>")
    redactor.add(tempfile.gettempdir(), "<tmp>")
    if getattr(config, "binary", None):
        redactor.add(Path(config.binary).resolve().parent, "<engine>")
    for p in extra_paths:
        if p:
            redactor.add(p, "<path>")
    return redactor


def pack_stdio(
    *,
    stdout: str,
    stderr: str,
    file_store: FileStore,
    redactor: PathRedactor,
    policy: str = "auto",
    inline_limit: int = 64 * 1024,
    preview_bytes: int = 4096,
    name_prefix: str = "out",
    max_stdout_bytes: int | None = None,
    max_stderr_bytes: int | None = None,
) -> dict[str, Any]:
    """脱敏并按 result_policy 打包 stdout/stderr。"""
    if max_stdout_bytes is not None and max_stdout_bytes >= 0:
        raw = stdout.encode("utf-8", errors="replace")[:max_stdout_bytes]
        stdout = raw.decode("utf-8", errors="replace")
        if len(stdout.encode("utf-8", errors="replace")) >= max_stdout_bytes:
            stdout += "\n...[truncated]"
    if max_stderr_bytes is not None and max_stderr_bytes >= 0:
        raw = stderr.encode("utf-8", errors="replace")[:max_stderr_bytes]
        stderr = raw.decode("utf-8", errors="replace")
        if len(stderr.encode("utf-8", errors="replace")) >= max_stderr_bytes:
            stderr += "\n...[truncated]"
    return apply_output_policy(
        stdout=stdout,
        stderr=stderr,
        file_store=file_store,
        policy=policy,  # type: ignore[arg-type]
        inline_limit=inline_limit,
        preview_bytes=preview_bytes,
        name_prefix=name_prefix,
        redactor=redactor,
    )


def resolve_file_entry(spec: Any, file_store: FileStore) -> bytes:
    """解析 files 项：字符串 / FileRef / dict。"""
    if spec is None:
        return b""
    if isinstance(spec, str):
        try:
            import base64

            return base64.b64decode(spec, validate=True)
        except Exception:
            return spec.encode("utf-8")
    if isinstance(spec, dict):
        if spec.get("file_id"):
            data = file_store.read_bytes(str(spec["file_id"]))
            if data is None:
                raise ValueError(f"file_id not found: {spec['file_id']}")
            return data
        content = spec.get("content")
        if content is None:
            return b""
        if spec.get("base64"):
            import base64

            return base64.b64decode(content)
        return str(content).encode("utf-8")
    # pydantic model
    if hasattr(spec, "file_id") and spec.file_id:
        data = file_store.read_bytes(str(spec.file_id))
        if data is None:
            raise ValueError(f"file_id not found: {spec.file_id}")
        return data
    if hasattr(spec, "content") and spec.content is not None:
        if getattr(spec, "base64", False):
            import base64

            return base64.b64decode(spec.content)
        return str(spec.content).encode("utf-8")
    return b""


def expand_cases(
    cases: list[dict[str, Any]] | None,
    bundle_file_id: str | None,
    file_store: FileStore,
) -> list[dict[str, Any]]:
    """合并显式 cases 与 bundle 解包结果。"""
    out: list[dict[str, Any]] = list(cases or [])
    if bundle_file_id:
        data = file_store.read_bytes(bundle_file_id)
        if data is None:
            raise ValueError(f"case_bundle_file_id not found: {bundle_file_id}")
        entry = file_store.get(bundle_file_id)
        name = entry.name if entry else "bundle.zip"
        parsed = extract_case_bundle(data, file_store=file_store, filename=name)
        out.extend(parsed["cases"])
    if not out:
        raise ValueError("cases must not be empty")
    return out


async def parse_json_or_multipart(request: Request, model_cls: type) -> Any:
    """支持 application/json 或 multipart（payload JSON + 文件字段）。

    文件字段名：
    - ``file`` / ``files``：入库，file_id 写入返回对象的 ``_uploaded`` 列表
    - ``source`` / ``code``：若无文件则读入对应文本字段
    - ``bundle``：测例包，入库并设置 case_bundle_file_id
    - 其他：作为 copy_in 相对路径入库到 ``_upload_map``
    """
    content_type = (request.headers.get("content-type") or "").lower()
    if "multipart/form-data" in content_type:
        form = await request.form()
        payload_raw = form.get("payload")
        if payload_raw is None:
            raise HTTPException(status_code=400, detail="multipart requires payload JSON field")
        if hasattr(payload_raw, "read"):
            payload_text = (await payload_raw.read()).decode("utf-8")  # type: ignore[misc]
        else:
            payload_text = str(payload_raw)
        try:
            data = json.loads(payload_text)
        except json.JSONDecodeError as exc:
            raise HTTPException(status_code=400, detail=f"invalid payload JSON: {exc}") from exc

        orch = request.app.state.orchestrator
        uploaded: list[str] = []
        upload_map: dict[str, str] = {}
        max_file = int(orch.config.upload_max_file_bytes)
        max_files = int(orch.config.upload_max_multipart_files)
        max_total = int(orch.config.upload_max_multipart_total_bytes)
        total_bytes = 0
        file_count = 0

        for key, value in form.multi_items():
            if key == "payload":
                continue
            if not isinstance(value, UploadFile):
                # 普通表单字段可覆盖 payload
                if key in {"language", "source", "code", "stdin", "mode"}:
                    data[key] = value
                continue
            file_count += 1
            ensure_upload_count(file_count, max_files=max_files, label="multipart files")
            content = await read_upload_capped(
                value, max_bytes=max_file, label=value.filename or key
            )
            total_bytes += len(content)
            if max_total > 0 and total_bytes > max_total:
                raise HTTPException(
                    status_code=413,
                    detail=f"multipart total upload exceeds {max_total} bytes",
                )
            name = sanitize_filename(value.filename or key)
            file_id = orch.file_store.put(content, name=name)
            uploaded.append(file_id)
            if key in {"file", "files"}:
                continue
            if key == "bundle":
                data["case_bundle_file_id"] = file_id
                continue
            if key in {"source", "code"} and "source" not in data and "code" not in data:
                try:
                    text = content.decode("utf-8")
                except UnicodeDecodeError:
                    text = content.decode("utf-8", errors="replace")
                if key == "code" or "code" in model_cls.model_fields:
                    data.setdefault("code", text)
                data.setdefault("source", text)
                continue
            # 相对路径字段
            try:
                rel = sanitize_relative_path(key)
            except ValueError:
                rel = name
            upload_map[rel] = file_id

        body = model_cls.model_validate(data)
        # 挂到对象上供路由使用（非 schema 字段）
        object.__setattr__(body, "_uploaded", uploaded)
        object.__setattr__(body, "_upload_map", upload_map)
        return body

    # JSON
    try:
        data = await request.json()
    except Exception as exc:
        raise HTTPException(status_code=400, detail="expected JSON body") from exc
    return model_cls.model_validate(data)


def merge_upload_files_into_run(body: Any) -> Any:
    """将 multipart 上传的相对路径合并进 RunRequest.files。"""
    upload_map: dict[str, str] = getattr(body, "_upload_map", {}) or {}
    if not upload_map:
        return body
    from spark_sandbox.server.models.run import FileRef

    files = dict(getattr(body, "files", None) or {})
    for rel, fid in upload_map.items():
        files[rel] = FileRef(file_id=fid)
    body.files = files
    return body
