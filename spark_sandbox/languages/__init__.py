"""语言规格与目录：从 YAML 加载编译/运行命令模板。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

import json
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Iterable

import yaml

from spark_sandbox.types import Limits

# 与引擎 seccomp_profile_names() 对齐（含 none）；加载时校验引用。
KNOWN_SECCOMP_PROFILES: frozenset[str] = frozenset(
    {
        "none",
        "c_cpp",
        "c_cpp_file_io",
        "general",
        "golang",
        "node",
        "sql_client",
    }
)

# 约定源文件名（兼容旧调用；完整表以 languages.yaml 为准）。
SOURCE_FILENAMES: dict[str, str] = {
    "c11": "main.c",
    "cpp17": "main.cpp",
    "python3": "main.py",
    "java17": "Main.java",
    "go": "main.go",
    "nodejs": "main.js",
    "rust": "main.rs",
    "sql_sqlite": "main.sql",
    "sql_mysql": "main.sql",
    "sql_sqlserver": "main.sql",
}


def default_languages_path() -> Path:
    """仓库内默认语言配置路径。"""
    return Path(__file__).resolve().parents[2] / "configs" / "languages.yaml"


@dataclass(slots=True)
class CommandSpec:
    """一条编译或运行命令的规格（argv、环境、seccomp、限制等）。"""

    argv: list[str]
    env: list[str] = field(default_factory=list)
    seccomp: str = "none"
    limits: Limits | None = None
    memory_limit_check_only: bool = False
    output: str = ""

    def to_dict(self) -> dict[str, Any]:
        """序列化为引擎语言配置中的命令字典。"""
        data: dict[str, Any] = {
            "argv": self.argv,
            "env": self.env,
            "seccomp": self.seccomp,
            "memory_limit_check_only": self.memory_limit_check_only,
        }
        if self.limits is not None:
            data["limits"] = self.limits.to_dict()
        if self.output:
            data["output"] = self.output
        return data

    @classmethod
    def from_dict(cls, data: dict[str, Any] | None) -> CommandSpec:
        """从字典反序列化命令规格。"""
        if not data:
            raise ValueError("command spec must be a mapping")
        argv = data.get("argv")
        if not isinstance(argv, list) or not argv:
            raise ValueError("command argv must be a non-empty list")
        limits_raw = data.get("limits")
        limits = Limits.from_dict(limits_raw) if isinstance(limits_raw, dict) else None
        return cls(
            argv=[str(x) for x in argv],
            env=[str(x) for x in (data.get("env") or [])],
            seccomp=str(data.get("seccomp") or "none"),
            limits=limits,
            memory_limit_check_only=bool(data.get("memory_limit_check_only", False)),
            output=str(data.get("output") or ""),
        )


@dataclass(slots=True)
class LanguageSpec:
    """一种语言的完整规格：源文件名、可选编译命令与运行命令。"""

    id: str
    source_filename: str
    run: CommandSpec
    exe_filename: str = "main"
    compile: CommandSpec | None = None
    label: str = ""
    isolate_network: bool | None = None
    default_variables: dict[str, str] = field(default_factory=dict)

    def to_dict(self) -> dict[str, Any]:
        """序列化为引擎语言配置字典（不含编排层字段）。"""
        data: dict[str, Any] = {
            "id": self.id,
            "source_filename": self.source_filename,
            "exe_filename": self.exe_filename,
            "run": self.run.to_dict(),
        }
        if self.compile is not None:
            data["compile"] = self.compile.to_dict()
        return data

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> LanguageSpec:
        """从字典反序列化语言规格。"""
        if not isinstance(data, dict):
            raise ValueError("language spec must be a mapping")
        lang_id = str(data.get("id") or "").strip()
        if not lang_id:
            raise ValueError("language id is required")
        run_raw = data.get("run")
        if not isinstance(run_raw, dict):
            raise ValueError(f"language {lang_id}: run command is required")
        compile_raw = data.get("compile")
        compile_spec = CommandSpec.from_dict(compile_raw) if isinstance(compile_raw, dict) else None
        isolate = data.get("isolate_network")
        isolate_network = None if isolate is None else bool(isolate)
        defaults = data.get("default_variables") or {}
        if not isinstance(defaults, dict):
            raise ValueError(f"language {lang_id}: default_variables must be a mapping")
        return cls(
            id=lang_id,
            source_filename=str(data.get("source_filename") or SOURCE_FILENAMES.get(lang_id, "main.txt")),
            exe_filename=str(data.get("exe_filename") or "main"),
            run=CommandSpec.from_dict(run_raw),
            compile=compile_spec,
            label=str(data.get("label") or lang_id),
            isolate_network=isolate_network,
            default_variables={str(k): str(v) for k, v in defaults.items()},
        )


class LanguagesConfig:
    """语言目录：增删查、导出 JSON、列出对外公开语言。"""

    def __init__(self, languages: Iterable[LanguageSpec] = ()) -> None:
        self._languages: dict[str, LanguageSpec] = {}
        for language in languages:
            self.add(language)

    def add(self, language: LanguageSpec, *, replace: bool = True) -> LanguagesConfig:
        """注册或替换一种语言规格。"""
        if not replace and language.id in self._languages:
            raise ValueError(f"language already exists: {language.id}")
        self._languages[language.id] = language
        return self

    def get(self, language_id: str) -> LanguageSpec:
        """按 id 获取语言规格；不存在则抛 KeyError。"""
        return self._languages[language_id]

    def has(self, language_id: str) -> bool:
        """判断是否已注册指定语言。"""
        return language_id in self._languages

    def keys(self) -> list[str]:
        """返回对外公开的语言 KEY 列表。"""
        return list(self._languages.keys())

    def ids(self) -> list[str]:
        """返回全部已注册语言 id（含内部语言）。"""
        return list(self._languages.keys())

    def list_public(self) -> list[dict[str, str]]:
        """列出公开语言的简要元数据，供 ``/v1/languages`` 使用。"""
        out = []
        for key in self.keys():
            lang = self._languages[key]
            out.append(
                {
                    "id": lang.id,
                    "label": lang.label or lang.id,
                    "source_filename": lang.source_filename,
                }
            )
        return out

    def to_dict(self) -> dict[str, Any]:
        """导出完整语言目录字典。"""
        return {"languages": [language.to_dict() for language in self._languages.values()]}

    def write_json(self, path: str | Path) -> Path:
        """将语言目录写入 JSON 文件，返回目标路径。"""
        target = Path(path)
        target.write_text(json.dumps(self.to_dict(), indent=2), encoding="utf-8")
        return target


def _validate_seccomp(lang: LanguageSpec) -> None:
    """校验语言引用的 seccomp 名是否在已知集合内。"""
    names = [lang.run.seccomp]
    if lang.compile is not None:
        names.append(lang.compile.seccomp)
    for name in names:
        if name not in KNOWN_SECCOMP_PROFILES:
            raise ValueError(
                f"language {lang.id}: unknown seccomp profile {name!r}; "
                f"known={sorted(KNOWN_SECCOMP_PROFILES)}"
            )


def load_languages(
    path: str | Path | None = None,
    *,
    enabled: list[str] | None = None,
    compile_limits: Limits | None = None,
    validate_seccomp: bool = True,
) -> LanguagesConfig:
    """从 YAML 加载语言表，并按 enabled 过滤。

    ``compile_limits``：当某语言 compile.limits 为空时填入（与服务端 default_compile_limits 对齐）。
    """
    target = Path(path) if path else default_languages_path()
    raw = yaml.safe_load(target.read_text(encoding="utf-8")) or {}
    if not isinstance(raw, dict):
        raise ValueError(f"languages file must contain a mapping: {target}")
    rows = raw.get("languages")
    if not isinstance(rows, list):
        raise ValueError(f"languages file must contain a languages list: {target}")

    catalog: dict[str, LanguageSpec] = {}
    for item in rows:
        if not isinstance(item, dict):
            raise ValueError("each language entry must be a mapping")
        lang = LanguageSpec.from_dict(item)
        if compile_limits is not None and lang.compile is not None and lang.compile.limits is None:
            lang.compile.limits = compile_limits
        if validate_seccomp:
            _validate_seccomp(lang)
        catalog[lang.id] = lang
        SOURCE_FILENAMES[lang.id] = lang.source_filename

    cfg = LanguagesConfig()
    keys = enabled if enabled is not None else list(catalog.keys())
    for key in keys:
        if key in catalog:
            cfg.add(catalog[key])
        elif enabled is not None:
            raise ValueError(f"enabled language not found in {target}: {key}")
    return cfg


def compiled_language(
    *,
    id: str,
    source_filename: str | None = None,
    exe_filename: str = "main",
    compile_argv: list[str],
    run_argv: list[str] | None = None,
    compile_limits: Limits | None = None,
    run_seccomp: str = "c_cpp",
    compile_env: list[str] | None = None,
    run_env: list[str] | None = None,
    label: str = "",
    memory_limit_check_only: bool = False,
) -> LanguageSpec:
    """构造需要编译步骤的语言规格（如 C/C++/Go/Java）。"""
    return LanguageSpec(
        id=id,
        source_filename=source_filename or SOURCE_FILENAMES.get(id, "main.txt"),
        exe_filename=exe_filename,
        label=label or id,
        compile=CommandSpec(
            argv=compile_argv,
            env=compile_env or [],
            seccomp="none",
            limits=compile_limits,
        ),
        run=CommandSpec(
            argv=run_argv or ["{exe}"],
            env=run_env or [],
            seccomp=run_seccomp,
            memory_limit_check_only=memory_limit_check_only,
        ),
    )


def script_language(
    *,
    id: str,
    source_filename: str | None = None,
    argv: list[str],
    env: list[str] | None = None,
    seccomp: str = "general",
    memory_limit_check_only: bool = True,
    label: str = "",
) -> LanguageSpec:
    """构造解释型/脚本语言规格（无编译步骤）。"""
    return LanguageSpec(
        id=id,
        source_filename=source_filename or SOURCE_FILENAMES.get(id, "main.txt"),
        exe_filename=source_filename or SOURCE_FILENAMES.get(id, "main.txt"),
        label=label or id,
        run=CommandSpec(
            argv=argv,
            env=env or [],
            seccomp=seccomp,
            memory_limit_check_only=memory_limit_check_only,
        ),
    )


def builtin_languages(
    *,
    enabled: list[str] | None = None,
    compile_limits: Limits | None = None,
    languages_file: str | Path | None = None,
) -> LanguagesConfig:
    """加载语言 YAML（默认 configs/languages.yaml），并按 enabled 过滤。"""
    return load_languages(
        languages_file,
        enabled=enabled,
        compile_limits=compile_limits,
    )


__all__ = [
    "KNOWN_SECCOMP_PROFILES",
    "SOURCE_FILENAMES",
    "CommandSpec",
    "LanguageSpec",
    "LanguagesConfig",
    "builtin_languages",
    "compiled_language",
    "default_languages_path",
    "load_languages",
    "script_language",
]
