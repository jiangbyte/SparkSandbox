cmake_minimum_required(VERSION 3.16)
project(spark_sandbox LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_CXX_EXTENSIONS OFF)

find_package(Threads REQUIRED)
find_package(PkgConfig REQUIRED)
pkg_check_modules(SECCOMP REQUIRED libseccomp)

add_executable(sparksandbox
    src/main.cpp
    src/json_io_status.cpp
    src/json_io_parse.cpp
    src/json_io_serialize.cpp
    src/language.cpp
    src/runner_support.cpp
    src/runner_cgroup.cpp
    src/runner_child.cpp
    src/runner_classify.cpp
    src/runner.cpp
    src/interactive.cpp
    src/judge.cpp
    src/seccomp/context.cpp
    src/seccomp/layers.cpp
    src/seccomp/registry.cpp
    src/seccomp/profiles/register_all.cpp
    src/seccomp/profiles/c_cpp.cpp
    src/seccomp/profiles/general.cpp
    src/seccomp/profiles/golang.cpp
    src/seccomp/profiles/node.cpp
    src/seccomp/profiles/sql_client.cpp
)

target_include_directories(sparksandbox PRIVATE
    include
    third_party/argparse/include
    third_party
    ${SECCOMP_INCLUDE_DIRS}
)

target_compile_options(sparksandbox PRIVATE -Wall -Wextra -Wpedantic -O2)
target_link_libraries(sparksandbox PRIVATE Threads::Threads ${SECCOMP_LIBRARIES})
