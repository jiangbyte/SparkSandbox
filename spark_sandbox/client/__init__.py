"""仓库内测 HTTP 辅助（同步/异步）；非对外交付的客户端 SDK。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from typing import Any

import httpx

from spark_sandbox.signing import httpx_signing_hook


class SparkSandboxClient:
    """同步 HTTP 客户端：健康检查、语言列表、执行与文件接口。"""

    def __init__(
        self,
        base_url: str = "http://127.0.0.1:8080",
        *,
        signing_secret: str | None = None,
        timeout: float = 120.0,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.signing_secret = (signing_secret or "").strip() or None
        event_hooks = {}
        if self.signing_secret:
            event_hooks["request"] = [httpx_signing_hook(self.signing_secret)]
        self._client = httpx.Client(
            base_url=self.base_url,
            timeout=timeout,
            event_hooks=event_hooks,
        )

    def close(self) -> None:
        """关闭底层 HTTP 连接。"""
        self._client.close()

    def __enter__(self) -> SparkSandboxClient:
        return self

    def __exit__(self, *args: object) -> None:
        self.close()

    def health(self) -> dict[str, Any]:
        """查询服务健康状态。"""
        return self._client.get("/v1/health").raise_for_status().json()

    def languages(self) -> list[str]:
        """获取服务端支持的语言标识列表。"""
        data = self._client.get("/v1/languages").raise_for_status().json()
        return list(data.get("keys") or [item["id"] for item in data.get("languages", [])])

    def languages_detail(self) -> dict[str, Any]:
        """获取语言列表的完整 JSON 响应。"""
        return self._client.get("/v1/languages").raise_for_status().json()

    def run(self, **payload: Any) -> dict[str, Any]:
        """调用 ``/v1/run`` 执行代码。"""
        return self._client.post("/v1/run", json=payload).raise_for_status().json()

    def run_cases(self, **payload: Any) -> dict[str, Any]:
        """调用 ``/v1/run_cases`` 多测例执行。"""
        return self._client.post("/v1/run_cases", json=payload).raise_for_status().json()

    def run_cases_batch(self, submissions: list[dict[str, Any]]) -> dict[str, Any]:
        """批量多测例执行。"""
        return (
            self._client.post("/v1/run_cases/batch", json={"submissions": submissions})
            .raise_for_status()
            .json()
        )

    def exec(self, cmds: list[dict[str, Any]]) -> dict[str, Any]:
        """调用 ``/v1/exec`` 顺序执行底层命令。"""
        return self._client.post("/v1/exec", json={"cmds": cmds}).raise_for_status().json()

    def upload_file(self, content: bytes, filename: str = "file") -> str:
        """上传文件到文件仓，返回 file_id。"""
        resp = self._client.post(
            "/v1/files",
            files={"file": (filename, content)},
        ).raise_for_status()
        return str(resp.json()["file_id"])

    def download_file(self, file_id: str) -> bytes:
        """按 file_id 下载文件内容。"""
        return self._client.get(f"/v1/files/{file_id}").raise_for_status().content

    def delete_file(self, file_id: str) -> None:
        """删除文件仓中的指定文件（POST /v1/files/delete）。"""
        self._client.post("/v1/files/delete", json={"file_id": file_id}).raise_for_status()


class AsyncSparkSandboxClient:
    """异步 HTTP 客户端，接口语义与同步客户端一致。"""

    def __init__(
        self,
        base_url: str = "http://127.0.0.1:8080",
        *,
        signing_secret: str | None = None,
        timeout: float = 120.0,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.signing_secret = (signing_secret or "").strip() or None
        event_hooks = {}
        if self.signing_secret:
            event_hooks["request"] = [httpx_signing_hook(self.signing_secret)]
        self._client = httpx.AsyncClient(
            base_url=self.base_url,
            timeout=timeout,
            event_hooks=event_hooks,
        )

    async def close(self) -> None:
        """关闭底层异步 HTTP 连接。"""
        await self._client.aclose()

    async def __aenter__(self) -> AsyncSparkSandboxClient:
        return self

    async def __aexit__(self, *args: object) -> None:
        await self.close()

    async def languages(self) -> list[str]:
        """异步获取支持的语言标识列表。"""
        resp = await self._client.get("/v1/languages")
        resp.raise_for_status()
        data = resp.json()
        return list(data.get("keys") or [item["id"] for item in data.get("languages", [])])

    async def health(self) -> dict[str, Any]:
        """异步查询服务健康状态。"""
        resp = await self._client.get("/v1/health")
        resp.raise_for_status()
        return resp.json()

    async def run(self, **payload: Any) -> dict[str, Any]:
        """异步调用 ``/v1/run``。"""
        resp = await self._client.post("/v1/run", json=payload)
        resp.raise_for_status()
        return resp.json()

    async def run_cases(self, **payload: Any) -> dict[str, Any]:
        """异步调用 ``/v1/run_cases``。"""
        resp = await self._client.post("/v1/run_cases", json=payload)
        resp.raise_for_status()
        return resp.json()

    async def exec(self, cmds: list[dict[str, Any]]) -> dict[str, Any]:
        """异步调用 ``/v1/exec``。"""
        resp = await self._client.post("/v1/exec", json={"cmds": cmds})
        resp.raise_for_status()
        return resp.json()
