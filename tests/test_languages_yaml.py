"""语言 YAML 加载与 seccomp 引用校验。"""

from __future__ import annotations

from pathlib import Path

import pytest

from spark_sandbox.languages import (
    KNOWN_SECCOMP_PROFILES,
    builtin_languages,
    default_languages_path,
    load_languages,
)
from spark_sandbox.types import IsolationConfig, Limits


def test_default_languages_yaml_exists():
    assert default_languages_path().is_file()


def test_load_languages_filters_enabled():
    langs = load_languages(enabled=["cpp17", "python3"])
    assert langs.has("cpp17")
    assert langs.has("python3")
    assert not langs.has("go")
    assert langs.get("cpp17").run.seccomp == "c_cpp"
    assert langs.get("python3").run.seccomp == "general"


def test_builtin_languages_reads_yaml():
    langs = builtin_languages(enabled=["c11", "nodejs"])
    assert set(langs.keys()) == {"c11", "nodejs"}


def test_sql_entries_use_sql_client_and_placeholders():
    catalog = load_languages(enabled=None)
    assert catalog.has("sql_sqlite")
    assert catalog.has("sql_mysql")
    assert catalog.has("sql_sqlserver")
    assert catalog.get("sql_sqlite").run.seccomp == "sql_client"
    assert catalog.get("sql_mysql").run.seccomp == "sql_client"
    assert catalog.get("sql_sqlserver").run.seccomp == "sql_client"
    assert catalog.get("sql_mysql").isolate_network is False
    mysql_argv = " ".join(catalog.get("sql_mysql").run.argv)
    assert "{db_host}" in mysql_argv
    assert "{source}" in mysql_argv
    assert "sql_client" in KNOWN_SECCOMP_PROFILES


def test_rust_uses_general_seccomp():
    catalog = load_languages(enabled=["rust"])
    assert catalog.get("rust").run.seccomp == "general"
    assert catalog.get("rust").compile is not None
    assert catalog.get("rust").compile.limits is not None
    assert catalog.get("rust").compile.limits.output_bytes >= 64 * 1024 * 1024


def test_unknown_seccomp_rejected(tmp_path: Path):
    bad = tmp_path / "bad.yaml"
    bad.write_text(
        """
languages:
  - id: weird
    source_filename: main.txt
    exe_filename: main.txt
    run:
      argv: [/bin/true]
      seccomp: not_a_real_profile
""",
        encoding="utf-8",
    )
    with pytest.raises(ValueError, match="unknown seccomp"):
        load_languages(bad, enabled=["weird"])


def test_compile_limits_filled_when_missing():
    langs = load_languages(
        enabled=["c11"],
        compile_limits=Limits(cpu_time_ms=12345, real_time_ms=15000),
    )
    assert langs.get("c11").compile is not None
    assert langs.get("c11").compile.limits is not None
    assert langs.get("c11").compile.limits.cpu_time_ms == 12345


def test_isolation_and_variables_helpers():
    from spark_sandbox.config import ServerConfig
    from spark_sandbox.orchestrator.core import OrchestratorCore

    cfg = ServerConfig(
        enabled_languages=["sql_mysql", "python3"],
        isolation=IsolationConfig(isolate_network=True),
        worker_pool_size=1,
        max_concurrency=1,
        allow_emergency_worker=False,
        binary="/bin/false",
    )
    # Avoid starting real pool: only use helpers via a minimal stub path.
    # OrchestratorCore starts worker pool — skip full init; test helpers on instance after patch.
    orch = object.__new__(OrchestratorCore)
    orch.config = cfg
    orch.isolation = cfg.isolation
    orch.languages = load_languages(enabled=["sql_mysql", "python3"])

    iso = orch.isolation_for_language("sql_mysql")
    assert iso.isolate_network is False
    iso_py = orch.isolation_for_language("python3")
    assert iso_py.isolate_network is True

    vars_merged = orch.variables_for_language(
        "sql_mysql", {"db_password": "secret", "db_name": "oj"}
    )
    assert vars_merged["db_host"] == "127.0.0.1"
    assert vars_merged["db_password"] == "secret"
    assert vars_merged["db_name"] == "oj"
