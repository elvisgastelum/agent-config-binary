# Makefile for git-clone installs: git clone, then make install.
#
# Targets:
#   build      compile ./cmd/agi into $(OUT) (default)
#   install    build, then install agi into $(DESTDIR)$(BINDIR) with the
#              agent-config and model-ladder alias symlinks
#   uninstall  remove agi and the aliases that link to it
#   test       go vet and go test over every package
#   clean      remove the build output $(OUT)
#
# Variables, all overridable on the command line or in the environment:
#   GO       go tool to run (default go)
#   PREFIX   install prefix (default $(HOME)/.local)
#   BINDIR   directory for the binary (default $(PREFIX)/bin)
#   DESTDIR  staging root prepended to BINDIR (default empty)
#   OUT      build output path (default agi)
#   VERSION  version stamped into the binary; defaults to the nearest git tag
#            (bare when HEAD is the tag and the tree is clean, otherwise
#            <tag>+<commits>.g<sha>[.dirty]). Empty keeps the dev version, so
#            make VERSION= forces a dev build.

GO ?= go
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
DESTDIR ?=
OUT ?= agi
VERSION ?= $(shell (git describe --tags --long --match 'v[0-9]*' --dirty=.dirty 2>/dev/null) | sed -n 's/^v\(.*\)-0-g[0-9a-f]*$$/\1/p; s/^v\(.*\)-\([0-9][0-9]*\)-g\([0-9a-f]*\)\(.*\)$$/\1+\2.g\3\4/p')

VERSION_PKG = github.com/elvisgastelum/agent-config/internal/version
ALIASES = agent-config model-ladder

.PHONY: build install uninstall test clean

build:
	@ver='$(VERSION)'; flags='-s -w'; \
	if [ -n "$$ver" ]; then flags="$$flags -X $(VERSION_PKG).Version=$$ver"; fi; \
	echo "building agi $${ver:-dev}"; \
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$$flags" -o "$(OUT)" ./cmd/agi

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 "$(OUT)" "$(DESTDIR)$(BINDIR)/agi"
	@for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name"; \
		ours=0; \
		if [ ! -e "$$link" ] && [ ! -L "$$link" ]; then \
			ours=1; \
		elif [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi ] || [ "$$target" = "$(BINDIR)/agi" ]; then ours=1; fi; \
		fi; \
		if [ "$$ours" = 1 ]; then \
			rm -f "$$link" && ln -s agi "$$link" || exit 1; \
		else \
			echo "warning: $$link exists and is not a link to agi; left it in place" >&2; \
		fi; \
	done
	@echo "installed agi and its aliases ($(ALIASES)) in $(DESTDIR)$(BINDIR)"

uninstall:
	@for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name"; \
		if [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi ] || [ "$$target" = "$(BINDIR)/agi" ]; then rm -f "$$link"; fi; \
		fi; \
	done
	@rm -f "$(DESTDIR)$(BINDIR)/agi"
	@echo "removed agi and its aliases from $(DESTDIR)$(BINDIR)"

test:
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -f "$(OUT)"
