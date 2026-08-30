from __future__ import annotations

from spark_sandbox.languages import LanguagesConfig, builtin_languages, compiled_language, script_language
from spark_sandbox.types import Limits


def default_test_languages() -> LanguagesConfig:
    return builtin_languages(enabled=["c11", "cpp17", "python3", "java17"])


def write_default_test_languages(path) -> None:
    default_test_languages().write_json(path)


def _compile_limits() -> Limits:
    return Limits(
        cpu_time_ms=3000,
        real_time_ms=5000,
        memory_bytes=512 * 1024 * 1024,
        stack_bytes=128 * 1024 * 1024,
        processes=-1,
        output_bytes=8 * 1024 * 1024,
    )


__all__ = [
    "LanguagesConfig",
    "Limits",
    "compiled_language",
    "default_test_languages",
    "script_language",
    "write_default_test_languages",
]
