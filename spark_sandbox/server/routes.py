"""HTTP 路由：健康检查、执行、pipeline、流式与文件仓接口。

沙箱只返回执行结果，不做答案比对。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import asyncio
import json
import queue
import time
from typing import Any

from fastapi import APIRouter, Depends, File, Form, Header, HTTPException, Request, UploadFile
from fastapi.responses import StreamingResponse

from spark_sandbox import __version__
from spark_sandbox.engine import SandboxError
from spark_sandbox.engine.bundle import extract_case_bundle
from spark_sandbox.engine.sanitize import sanitize_filename
from spark_sandbox.engine.upload_limits import (
    ensure_content_length,
    ensure_upload_count,
    read_upload_capped,
)
from spark_sandbox.orchestrator import Orchestrator
from spark_sandbox.orchestrator.helpers import (
    merge_upload_files_into_run,
    parse_json_or_multipart,
)
from spark_sandbox.server.models import (
    ExecRequest,
    ExecResponse,
    FileBundleResponse,
    FileDeleteRequest,
    FileUploadResponse,
    RunCasesBatchRequest,
    RunCasesBatchResponse,
    RunCasesRequest,
    RunCasesResponse,
    RunPipelineRequest,
    RunPipelineResponse,
    RunRequest,
    RunResponse,
)

router = APIRouter(prefix="/v1")


def get_orchestrator(request: Request) -> Orchestrator:
    """从应用状态取出编排器；未就绪时返回 503。"""
    orch: Orchestrator | None = getattr(request.app.state, "orchestrator", None)
    if orch is None:
        raise HTTPException(status_code=503, detail="orchestrator not ready")
    return orch


def verify_auth(
    request: Request,
    authorization: str | None = Header(default=None),
) -> None:
    """校验 Bearer Token；未配置 token 时跳过鉴权。"""
    token = getattr(request.app.state, "auth_token", "") or ""
    if not token:
        return
    if not authorization or not authorization.startswith("Bearer "):
        raise HTTPException(status_code=401, detail="missing bearer token")
    if authorization.removeprefix("Bearer ").strip() != token:
        raise HTTPException(status_code=401, detail="invalid token")


@router.get("/health")
async def health(orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """健康检查：版本与 worker 池统计。"""
    return {
        "status": "ok",
        "version": __version__,
        "pool": orch.pool.stats(),
        "compile_cache": orch.compile_cache.stats(),
    }


@router.get("/version")
async def version() -> dict[str, str]:
    """返回服务名称与版本号。"""
    return {"version": __version__, "name": "SparkSandbox"}


@router.get("/languages")
async def languages(orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """返回支持的语言键及可选元数据，供客户端发现。"""
    return {
        "keys": orch.languages.keys(),
        "languages": orch.languages.list_public(),
    }


@router.post("/run", response_model=RunResponse, dependencies=[Depends(verify_auth)])
async def run_code(request: Request, orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """在沙箱中编译并运行用户代码（单次 stdin），返回执行结果。支持 JSON 与 multipart。"""
    body: RunRequest = await parse_json_or_multipart(request, RunRequest)
    body = merge_upload_files_into_run(body)
    try:
        return await orch.run_limited(
            orch.run_sync,
            language=body.language,
            code=body.code,
            stdin=body.stdin,
            files=body.files,
            fetch_files=body.fetch_files,
            limits=body.limits.to_limits() if body.limits else None,
            compile_limits=body.compile_limits.to_limits() if body.compile_limits else None,
            result_policy=body.result_policy,
            output_mode=body.output_mode,
            max_stdout_bytes=body.max_stdout_bytes,
            max_stderr_bytes=body.max_stderr_bytes,
            session_id=body.session_id,
            variables=body.variables or None,
        )
    except SandboxError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc


@router.post("/run/stream", dependencies=[Depends(verify_auth)])
async def run_stream(request: Request, orch: Orchestrator = Depends(get_orchestrator)) -> StreamingResponse:
    """SSE 流式执行：运行期间 tail stdout/stderr 文件；与同步接口共享准入配额。"""
    body: RunRequest = await parse_json_or_multipart(request, RunRequest)
    body = merge_upload_files_into_run(body)

    async def event_gen():
        # 与 /run 等接口共享 semaphore，避免流式绕过限流打满 worker
        async with orch.admission:
            loop = asyncio.get_running_loop()
            out_q: queue.SimpleQueue = queue.SimpleQueue()
            sentinel = object()

            def produce() -> None:
                try:
                    for ev in orch.iter_run_stream_events(
                        language=body.language,
                        code=body.code,
                        stdin=body.stdin,
                        files=body.files,
                        fetch_files=body.fetch_files,
                        limits=body.limits.to_limits() if body.limits else None,
                        compile_limits=body.compile_limits.to_limits() if body.compile_limits else None,
                        result_policy=body.result_policy,
                        session_id=body.session_id,
                        variables=body.variables or None,
                    ):
                        out_q.put(ev)
                except Exception as exc:  # noqa: BLE001 — 传到消费端再抛
                    out_q.put(exc)
                finally:
                    out_q.put(sentinel)

            fut = loop.run_in_executor(orch.request_executor, produce)
            try:
                while True:
                    item = await asyncio.to_thread(out_q.get)
                    if item is sentinel:
                        break
                    if isinstance(item, Exception):
                        raise item
                    name = item.get("event", "message")
                    data = json.dumps(item.get("data", {}), ensure_ascii=False)
                    yield f"event: {name}\ndata: {data}\n\n"
            finally:
                await fut

    return StreamingResponse(event_gen(), media_type="text/event-stream")


def _cases_kwargs(body: RunCasesRequest | RunPipelineRequest) -> dict[str, Any]:
    return {
        "language": body.language,
        "source": getattr(body, "source", None) or getattr(body, "code", ""),
        "cases": [c.model_dump() for c in body.cases],
        "case_bundle_file_id": body.case_bundle_file_id,
        "stop_on_first_error": body.stop_on_first_error,
        "limits": body.limits.to_limits() if body.limits else None,
        "compile_limits": body.compile_limits.to_limits() if body.compile_limits else None,
        "case_parallelism": body.case_parallelism,
        "result_policy": body.result_policy,
        "checker": body.checker.model_dump() if getattr(body, "checker", None) else None,
        "variables": getattr(body, "variables", None) or None,
    }


@router.post("/run_cases", response_model=RunCasesResponse, dependencies=[Depends(verify_auth)])
async def run_cases(request: Request, orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """多测例执行：对多组输入分别运行并返回结果；可选 checker（只运行）。"""
    body: RunCasesRequest = await parse_json_or_multipart(request, RunCasesRequest)
    try:
        return await orch.run_limited(orch.run_cases_sync, **_cases_kwargs(body))
    except SandboxError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc


@router.post(
    "/run_cases/batch",
    response_model=RunCasesBatchResponse,
    dependencies=[Depends(verify_auth)],
)
async def run_cases_batch(
    body: RunCasesBatchRequest,
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, Any]:
    """批量多测例执行（提交级有界并行，再受全局准入限制）。"""
    try:
        gate = asyncio.Semaphore(max(1, int(orch.config.batch_parallelism)))

        async def one(sub: RunCasesRequest) -> dict[str, Any]:
            async with gate:
                return await orch.run_limited(orch.run_cases_sync, **_cases_kwargs(sub))

        results = await asyncio.gather(*[one(sub) for sub in body.submissions])
        return {"results": list(results)}
    except SandboxError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc


@router.post("/run_pipeline", response_model=RunPipelineResponse, dependencies=[Depends(verify_auth)])
async def run_pipeline(request: Request, orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """特判/交互编排：只运行用户程序与 checker/interactor。"""
    body: RunPipelineRequest = await parse_json_or_multipart(request, RunPipelineRequest)
    try:
        return await orch.run_limited(
            orch.run_pipeline_sync,
            mode=body.mode,
            language=body.language,
            source=body.source,
            cases=[c.model_dump() for c in body.cases],
            case_bundle_file_id=body.case_bundle_file_id,
            stop_on_first_error=body.stop_on_first_error,
            limits=body.limits.to_limits() if body.limits else None,
            compile_limits=body.compile_limits.to_limits() if body.compile_limits else None,
            case_parallelism=body.case_parallelism,
            result_policy=body.result_policy,
            checker=body.checker.model_dump() if body.checker else None,
            interactor=body.interactor.model_dump() if body.interactor else None,
            variables=body.variables or None,
        )
    except SandboxError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc


@router.post("/exec", response_model=ExecResponse, dependencies=[Depends(verify_auth)])
async def exec_cmds(
    body: ExecRequest,
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, Any]:
    """底层顺序执行多条沙箱命令。"""
    cmds = []
    for cmd in body.cmds:
        raw = cmd.model_dump()
        copy_in = {}
        for k, v in (raw.get("copy_in") or {}).items():
            copy_in[k] = v
        raw["copy_in"] = copy_in
        cmds.append(raw)
    try:
        return await orch.run_limited(orch.exec_sync, cmds)
    except SandboxError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc


@router.get("/files", dependencies=[Depends(verify_auth)])
async def list_files(orch: Orchestrator = Depends(get_orchestrator)) -> dict[str, Any]:
    """列出文件仓脱敏元数据（不含磁盘绝对路径）。"""
    return {"files": orch.file_store.list_meta(), "ids": orch.file_store.list_ids()}


@router.post("/files", response_model=FileUploadResponse, dependencies=[Depends(verify_auth)])
async def upload_file(
    request: Request,
    file: UploadFile = File(...),
    ttl: int | None = Form(default=None),
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, str]:
    """上传文件到文件仓（受 upload_max_file_bytes 限制）。"""
    max_bytes = orch.config.upload_max_file_bytes
    ensure_content_length(request.headers.get("content-length"), max_bytes=max_bytes)
    content = await read_upload_capped(file, max_bytes=max_bytes, label="file")
    name = sanitize_filename(file.filename or "file")
    file_id = orch.file_store.put(content, name=name, ttl_seconds=ttl)
    return {"file_id": file_id, "name": name}


@router.post("/files/batch", dependencies=[Depends(verify_auth)])
async def upload_files_batch(
    request: Request,
    files: list[UploadFile] = File(...),
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, Any]:
    """批量上传文件（数量与单文件大小均受限）。"""
    ensure_upload_count(len(files), max_files=orch.config.upload_max_batch_files)
    max_bytes = orch.config.upload_max_file_bytes
    items = []
    for f in files:
        content = await read_upload_capped(f, max_bytes=max_bytes, label=f.filename or "file")
        name = sanitize_filename(f.filename or "file")
        file_id = orch.file_store.put(content, name=name)
        items.append({"file_id": file_id, "name": name})
    return {"files": items}


@router.post("/files/bundle", response_model=FileBundleResponse, dependencies=[Depends(verify_auth)])
async def upload_bundle(
    request: Request,
    file: UploadFile = File(...),
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, Any]:
    """上传测例包（zip/tar），解包入库并返回 cases 索引。"""
    max_bytes = orch.config.upload_max_bundle_bytes
    ensure_content_length(request.headers.get("content-length"), max_bytes=max_bytes, label="bundle")
    content = await read_upload_capped(file, max_bytes=max_bytes, label="bundle")
    name = sanitize_filename(file.filename or "bundle.zip")
    try:
        parsed = extract_case_bundle(content, file_store=orch.file_store, filename=name)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc
    return parsed


@router.get("/files/{file_id}", dependencies=[Depends(verify_auth)])
async def download_file(file_id: str, orch: Orchestrator = Depends(get_orchestrator)):
    """按 file_id 下载文件内容。"""
    from fastapi.responses import Response

    data = orch.file_store.read_bytes(file_id)
    if data is None:
        raise HTTPException(status_code=404, detail="file not found")
    entry = orch.file_store.get(file_id)
    filename = sanitize_filename(entry.name if entry else file_id)
    return Response(
        content=data,
        media_type="application/octet-stream",
        headers={"Content-Disposition": f'attachment; filename="{filename}"'},
    )


@router.post("/files/delete", dependencies=[Depends(verify_auth)])
async def delete_file(
    body: FileDeleteRequest,
    orch: Orchestrator = Depends(get_orchestrator),
) -> dict[str, bool]:
    """删除文件仓中的指定文件（仅允许 POST）。"""
    ok = orch.file_store.delete(body.file_id)
    if not ok:
        raise HTTPException(status_code=404, detail="file not found")
    return {"deleted": True}


@router.get("/metrics")
async def metrics(request: Request, orch: Orchestrator = Depends(get_orchestrator)) -> Any:
    """Prometheus 文本格式指标；禁用时返回 404。"""
    if not getattr(request.app.state, "enable_metrics", True):
        raise HTTPException(status_code=404, detail="metrics disabled")
    from fastapi.responses import PlainTextResponse

    stats = orch.pool.stats()
    started = getattr(request.app.state, "started_at", time.time())
    lines = [
        "# HELP spark_sandbox_up 1 if server is up",
        "# TYPE spark_sandbox_up gauge",
        "spark_sandbox_up 1",
        "# HELP spark_sandbox_uptime_seconds Server uptime",
        "# TYPE spark_sandbox_uptime_seconds gauge",
        f"spark_sandbox_uptime_seconds {time.time() - started:.0f}",
        "# HELP spark_sandbox_pool_size Worker pool size",
        "# TYPE spark_sandbox_pool_size gauge",
        f"spark_sandbox_pool_size {stats['pool_size']}",
        "# HELP spark_sandbox_pool_active Active workers",
        "# TYPE spark_sandbox_pool_active gauge",
        f"spark_sandbox_pool_active {stats['active_count']}",
        "# HELP spark_sandbox_pool_available Available workers",
        "# TYPE spark_sandbox_pool_available gauge",
        f"spark_sandbox_pool_available {stats['available_count']}",
        "# HELP spark_sandbox_borrow_total Borrow operations",
        "# TYPE spark_sandbox_borrow_total counter",
        f"spark_sandbox_borrow_total {stats['borrow_count']}",
        "# HELP spark_sandbox_queue_timeout_total Queue timeouts",
        "# TYPE spark_sandbox_queue_timeout_total counter",
        f"spark_sandbox_queue_timeout_total {stats['queue_timeout_count']}",
    ]
    return PlainTextResponse("\n".join(lines) + "\n", media_type="text/plain; version=0.0.4")
