# remarkabit: build and deploy AppLoad apps to a reMarkable 2.
#   make tools                 one-time: Qt rcc + preview libs into .tools/
#   make build APP=maze        apps/maze -> build/maze
#   make preview APP=maze      headless screenshot at build/maze-preview.png
#   make deploy APP=maze       build + copy to the tablet (USB, else the Cloudflare link)
#   make restart               restart xochitl with xovi (reloads every app), unless the
#                              pen is in use, the restart budget is spent or xovi is held off
#   make logs                  follow xochitl's log on the tablet
#   make reinstall             re-apply system changes after an OS update (USB)
#   make link-test             unit + local end-to-end tests of the Cloudflare link
#   make link-install          rebuild/restart bridge + tunnel, re-provision the tablet (USB)
#   make update-agent          build the tablet's link agent and send it over the link; the tablet
#                              goes back to the old one by itself if the new one does not work
#   make rotate-key            new shared key, pushed to the tablet over the link
SHELL := /bin/bash
APP ?= maze
PY  := .tools/venv/bin/python
export LD_LIBRARY_PATH := $(CURDIR)/.tools/sysroot/usr/lib/x86_64-linux-gnu

.PHONY: tools build preview deploy restart logs reinstall link-test link-install update-agent rotate-key ink-test shot
tools:
	python3 -m venv .tools/venv && $(PY) -m pip install -q PySide6-Essentials
	mkdir -p .tools/debs .tools/sysroot && cd .tools/debs && \
	  apt download libegl1 libglvnd0 libgl1 libglx0 libopengl0 libxkbcommon0 libfontconfig1 && \
	  for d in *.deb; do dpkg-deb -x $$d ../sysroot; done

build:
	scripts/build-app.sh $(APP)

preview:
	mkdir -p build && $(PY) -I tools/preview.py apps/$(APP) build/$(APP)-preview.png $(ARGS)

deploy: build
	scripts/deploy.sh $(APP)

# On-device ink test over USB: builds and copies the maze and the ink test app,
# restarts xochitl, opens each app with injected taps, draws with an injected
# pen and checks the screen buffer. Leaves the maze open.
ink-test:
	scripts/build-app.sh inktest && scripts/build-app.sh maze
	RM_OPEN=0 scripts/deploy.sh inktest && RM_OPEN=0 scripts/deploy.sh maze
	tools/py tools/rmdrive.py ink-test

# Save the tablet's screen to build/screen.png (USB).
shot:
	mkdir -p build && tools/py tools/rmdrive.py shot build/screen.png

restart:
	. scripts/rm-host.sh && if [[ $$RM_VIA == usb ]]; then tools/py tools/rmdrive.py restart; else $$RMCTL restart; fi

logs:
	. scripts/rm-host.sh && if [[ $$RM_VIA == usb ]]; then ssh rm2 'journalctl -u xochitl -f -n 50 | grep -v "Hashed derived"'; else $$RMCTL logs 100; fi

link-test:
	cd link && go test ./... && ./test-local.sh && ./test-update.sh

link-install:
	cd link && go build -o ../build/link/ ./cmd/rmlink-bridge ./cmd/rmctl
	install -m 755 build/link/rmlink-bridge build/link/rmctl ~/.local/opt/remarkabit/
	cp host/systemd/*.service ~/.config/systemd/user/ && systemctl --user daemon-reload
	systemctl --user restart remarkabit-bridge remarkabit-cloudflared
	scripts/link-provision.sh

# RM_FORCE=1: also while the pen or screen is in use (the pen stream pauses for some seconds).
update-agent:
	scripts/build-agent.sh
	cd link && go build -o ../build/link/ ./cmd/rmctl
	build/link/rmctl update-agent $(if $(filter 1,$(RM_FORCE)),--force) build/link/rmlink-agent-armv7

rotate-key:
	~/.local/opt/remarkabit/rmctl rotate

reinstall:
	scripts/rm-reinstall.sh
