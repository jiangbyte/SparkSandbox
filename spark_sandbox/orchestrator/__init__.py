"""编排层入口：组装 Orchestrator。

Copyright (c) 2026 SparkSandbox
Author: Charlie
"""

from __future__ import annotations

from spark_sandbox.orchestrator.cases_ops import CasesOps
from spark_sandbox.orchestrator.core import OrchestratorCore
from spark_sandbox.orchestrator.exec_ops import ExecOps
from spark_sandbox.orchestrator.pipeline_ops import PipelineOps
from spark_sandbox.orchestrator.run_ops import RunOps
from spark_sandbox.orchestrator.util import EngineResult

__all__ = ["EngineResult", "Orchestrator"]


class Orchestrator(OrchestratorCore, RunOps, CasesOps, PipelineOps, ExecOps):
    """沙箱编排器：run / run_cases / run_pipeline / exec / stream。"""

    pass
