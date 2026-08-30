CXX ?= c++
PKG_CONFIG ?= pkg-config
BUILD_DIR ?= build
TARGET := $(BUILD_DIR)/sparksandbox

CXXFLAGS ?= -std=c++20 -O2 -Wall -Wextra -Wpedantic
CPPFLAGS := -Iinclude -Ithird_party/argparse/include -Ithird_party $(shell $(PKG_CONFIG) --cflags libseccomp)
LDLIBS := $(shell $(PKG_CONFIG) --libs libseccomp) -pthread

SOURCES := \
	src/main.cpp \
	src/json_io_status.cpp \
	src/json_io_parse.cpp \
	src/json_io_serialize.cpp \
	src/language.cpp \
	src/runner_support.cpp \
	src/runner_cgroup.cpp \
	src/runner_child.cpp \
	src/runner_classify.cpp \
	src/runner.cpp \
	src/interactive.cpp \
	src/judge.cpp \
	src/seccomp/context.cpp \
	src/seccomp/layers.cpp \
	src/seccomp/registry.cpp \
	src/seccomp/profiles/register_all.cpp \
	src/seccomp/profiles/c_cpp.cpp \
	src/seccomp/profiles/general.cpp \
	src/seccomp/profiles/golang.cpp \
	src/seccomp/profiles/node.cpp \
	src/seccomp/profiles/sql_client.cpp


OBJECTS := $(patsubst src/%.cpp,$(BUILD_DIR)/%.o,$(SOURCES))

.PHONY: all clean run deps test test-unit test-modes test-root benchmark

all: $(TARGET)

$(TARGET): $(OBJECTS)
	$(CXX) $(OBJECTS) $(LDLIBS) -o $@

$(BUILD_DIR)/%.o: src/%.cpp
	@mkdir -p $(dir $@)
	$(CXX) $(CPPFLAGS) $(CXXFLAGS) -c $< -o $@

deps:
	python3 -m pip install -r requirements.txt

run: $(TARGET)
	SPARK_SANDBOX_BINARY="$(abspath $(TARGET))" \
	SPARK_SANDBOX_CONFIG="$${SPARK_SANDBOX_CONFIG:-configs/dev.yaml}" \
	PYTHONPATH=. \
	python3 -m spark_sandbox --host 127.0.0.1 --port 8080

test-unit:
	PYTHONPATH=. PYTHONDONTWRITEBYTECODE=1 python3 -m pytest tests/test_file_store.py tests/test_api_unit.py -q

test: $(TARGET) test-unit
	PYTHONPATH=. PYTHONDONTWRITEBYTECODE=1 python3 tests/run_smoke.py --binary $(TARGET)
	PYTHONPATH=. PYTHONDONTWRITEBYTECODE=1 python3 tests/test_http_integration.py

test-modes: test
	@echo "judge modes covered by smoke + http integration"

test-root: $(TARGET)
	@echo "root isolation: use configs/default.yaml with privileged container or root"

benchmark:
	PYTHONPATH=. python3 scripts/bench_http.py --count 20 --concurrency 4

clean:
	rm -rf $(BUILD_DIR)
