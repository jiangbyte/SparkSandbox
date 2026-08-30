from __future__ import annotations

from spark_sandbox.config import load_config
from spark_sandbox.languages import builtin_languages
from spark_sandbox.server.models import RunCasesRequest, RunRequest
from spark_sandbox.types import Status


def test_builtin_languages_include_core():
    langs = builtin_languages(enabled=["cpp17", "python3"])
    assert langs.has("cpp17")
    assert langs.has("python3")
    assert "python3" in langs.keys()


def test_run_request_model():
    req = RunRequest(language="python3", code="print(1)")
    assert req.language == "python3"


def test_run_cases_request_model():
    req = RunCasesRequest(
        language="python3",
        source="print(1)",
        cases=[{"stdin": "1"}],
    )
    assert len(req.cases) == 1
    assert req.cases[0].stdin == "1"


def test_status_values_are_execution_oriented():
    assert Status.SUCCEEDED.value == "succeeded"
    assert Status.COMPILE_FAILED.value == "compile_failed"
    assert "AC" not in {m.value for m in Status}
    assert "WA" not in {m.value for m in Status}


def test_run_request_has_result_policy_and_feedback_fields():
    req = RunRequest(
        language="python3",
        code="print(1)",
        result_policy="summary",
        output_mode="preview",
        session_id="s1",
    )
    assert req.result_policy == "summary"
    assert req.output_mode == "preview"


def test_run_pipeline_and_case_file_fields():
    from spark_sandbox.server.models import RunCaseModel, RunPipelineRequest

    req = RunPipelineRequest(
        mode="checker",
        language="python3",
        source="print(1)",
        cases=[RunCaseModel(stdin="1", answer_file_id="abc")],
        checker={"language": "cpp17", "source": "int main(){}"},
    )
    assert req.mode == "checker"
    assert req.cases[0].answer_file_id == "abc"


def test_load_dev_config():
    from pathlib import Path

    cfg = load_config(Path(__file__).resolve().parents[1] / "configs" / "dev.yaml")
    assert cfg.isolation.enable_namespaces is False
    assert cfg.cgroup.enabled is False
