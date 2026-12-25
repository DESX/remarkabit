#!/usr/bin/env bash
# Builds ncnn and rmread for the tablet's ARMv7 and compares speeds under qemu. Run on build01, from the repo's root:
#   remote --pull .tools/hwr/target/out 'bash tools/hwr/build.sh'
# .tools/hwr must hold armgcc.tar.xz, ncnn.tgz, qemu-arm-static and models/ (docs/on-device-reading.md says from where).
set -euo pipefail
src=$PWD/tools/hwr; cd .tools/hwr; mkdir -p target/out; cd target     # `remote` keeps folders named target
[ -d gcc ] || { rm -rf gcc.t; mkdir gcc.t; tar xJf ../armgcc.tar.xz -C gcc.t --strip-components 1; mv gcc.t gcc; }
[ -d ncnn ] || { rm -rf ncnn.t; mkdir ncnn.t; tar xzf ../ncnn.tgz -C ncnn.t --strip-components 1; mv ncnn.t ncnn; }
T=$PWD/gcc/bin/arm-none-linux-gnueabihf
F="-march=armv7-a -mfpu=neon-vfpv4 -mfloat-abi=hard -mtune=cortex-a7 -mfp16-format=ieee"
cmake -S ncnn -B arm -DCMAKE_BUILD_TYPE=Release -DNCNN_BUILD_TOOLS=OFF -DNCNN_BUILD_EXAMPLES=OFF -DNCNN_BUILD_TESTS=OFF -DNCNN_VULKAN=OFF \
  -DNCNN_BUILD_BENCHMARK=ON -DCMAKE_SYSTEM_NAME=Linux -DCMAKE_SYSTEM_PROCESSOR=armv7l -DCMAKE_C_COMPILER=$T-gcc -DCMAKE_CXX_COMPILER=$T-g++ \
  -DOpenMP_gomp_LIBRARY="$($T-gcc -print-file-name=libgomp.a)"   -DCMAKE_C_FLAGS="$F" -DCMAKE_CXX_FLAGS="$F" -DCMAKE_EXE_LINKER_FLAGS=-static -DCMAKE_INSTALL_PREFIX="$PWD/arm-inst" >arm.log
cmake --build arm -j8 --target install >>arm.log 2>&1 || { grep -m5 -A3 ' error:' arm.log; tail -5 arm.log; exit 1; }
$T-g++ $F -O3 -std=c++17 -static -fopenmp -Iarm-inst/include/ncnn "$src/rmread.cpp" arm-inst/lib/libncnn.a -o out/rmread
$T-strip out/rmread; ls -la out/rmread
# Our networks next to ncnn's reference networks, whose times on an i.MX7 Dual are published (ncnn/benchmark/README.md).
# Read only as ratios, in CPU seconds: an emulator's times are not the tablet's. One run each, without warming up.
sed -e 's/g_warmup_loop_count = 8/g_warmup_loop_count = 0/' -e 's/^        benchmark("\([^"]*\)", /        if (!strcmp(getenv("ONLY"), "\1")) &/' ncnn/benchmark/benchncnn.cpp >arm/one.cpp
$T-g++ $F -O3 -static -fopenmp -w -Iarm/src -Iarm/benchmark -Incnn/src -Incnn/benchmark arm/one.cpp arm/src/libncnn.a -o arm/one
one() { ONLY=$1 /usr/bin/time -o out/t.$1.$2 -f %U timeout 300 ../qemu-arm-static -cpu cortex-a7 arm/one 1 1 0 -1 0 "${@:3}" >/dev/null 2>&1; echo "$1 $2: $(tail -1 out/t.$1.$2) s"; }
export -f one
{ printf '%s ref\n' squeezenet mobilenet mobilenet_v3 resnet18
  printf "acc %s param=../models/acc.param 'shape=[%s,64,1]'\n" 256 256 512 512 1024 1024
  printf "b3 %s param=../models/b3.ncnn.param 'shape=[%s,48,3]'\n" 480 480 960 960
  printf "tiny %s param=../models/tiny.ncnn.param 'shape=[%s,48,3]'\n" 480 480 960 960
} | sed 's/^/one /' | tr '\n' '\0' | xargs -0 -P6 -I{} bash -c '{}' | tee out/bench.txt
