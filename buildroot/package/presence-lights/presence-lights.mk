################################################################################
#
# presence-lights: the Go program at the root of this repository
#
################################################################################

PRESENCE_LIGHTS_VERSION = local
PRESENCE_LIGHTS_SITE = $(BR2_EXTERNAL_LICHEE_LIGHTS_PATH)/..
PRESENCE_LIGHTS_SITE_METHOD = local

# Buildroot 2024.02 ships Go 1.22, older than go.mod needs, so use the build machine's Go
# (on PATH, or ~/.local/go). Override with PRESENCE_LIGHTS_GO=/path/to/go.
PRESENCE_LIGHTS_GO ?= $(firstword $(shell command -v go) $(wildcard $(HOME)/.local/go/bin/go))

PRESENCE_LIGHTS_GO_ENV = \
	GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 \
	GOFLAGS=-mod=vendor GOTOOLCHAIN=local GOPROXY=off \
	GOCACHE=$(BUILD_DIR)/presence-lights-gocache

define PRESENCE_LIGHTS_BUILD_CMDS
	@test -x "$(PRESENCE_LIGHTS_GO)" || \
		{ echo "presence-lights: Go not found; install it (version in go.mod) or set PRESENCE_LIGHTS_GO"; exit 1; }
	cd $(@D) && $(PRESENCE_LIGHTS_GO_ENV) $(PRESENCE_LIGHTS_GO) build \
		-trimpath -ldflags="-s -w" -o $(@D)/presence-lights.bin .
endef

define PRESENCE_LIGHTS_INSTALL_TARGET_CMDS
	$(INSTALL) -D -m 0755 $(@D)/presence-lights.bin $(TARGET_DIR)/usr/bin/presence-lights
endef

$(eval $(generic-package))
