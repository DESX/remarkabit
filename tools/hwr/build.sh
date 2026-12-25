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
  -DCMAKE_C_FLAGS="$F" -DCMAKE_CXX_FLAGS="$F" -DCMAKE_EXE_LINKER_FLAGS=-static -DCMAKE_INSTALL_PREFIX="$PWD/arm-inst" >arm.log
cmake --build arm -j8 --target install >>arm.log 2>&1 || { grep -m5 -A3 ' error:' arm.log; tail -5 arm.log; exit 1; }
$T-g++ $F -O3 -std=c++17 -static -fopenmp -Iarm-inst/include/ncnn "$src/rmread.cpp" arm-inst/lib/libncnn.a -o out/rmread
$T-strip out/rmread; ls -la out/rmread
# One thread, so other work on the machine matters little; the lowest of 4 runs. Read as ratios: qemu's times are not the tablet's.
q="../qemu-arm-static -cpu cortex-a7"; b=arm/benchmark/benchncnn
one() { timeout 100 $q $b 4 1 0 -1 0 param=$1 shape=[$2] 2>&1 | grep min | sed "s|^ *[^ ]*|$(basename $1) [$2]|"; }
for r in 1 2; do
  one ncnn/benchmark/squeezenet.param 227,227,3; for n in mobilenet mobilenet_v3 resnet18; do one ncnn/benchmark/$n.param 224,224,3; done
  for w in 256 512 1024; do one ../models/acc.param $w,64,1; done
  for w in 320 640 960; do one ../models/b3.ncnn.param $w,48,3; one ../models/tiny.ncnn.param $w,48,3; done
done | tee out/bench.txt
