# Makefile for git-clone installs: git clone, then make install.
#
# Targets:
#   build      compile ./cmd/agi into $(OUT) (default)
#   install    build, then install agi into $(DESTDIR)$(BINDIR) with the
#              agent-config and model-ladder aliases (symlinks; hard links when
#              EXE is set, because ln -s in Git Bash on Windows copies the file)
#   uninstall  remove agi and the aliases that link to it
#   test       go vet and go test over every package
#   clean      remove the build output $(OUT)
#
# Variables, all overridable on the command line or in the environment:
#   GO       go tool to run (default go)
#   PREFIX   install prefix (default $(HOME)/.local)
#   BINDIR   directory for the binary (default $(PREFIX)/bin)
#   DESTDIR  staging root prepended to BINDIR (default empty)
#   EXE      binary suffix: .exe when OS=Windows_NT (Git Bash on Windows),
#            empty elsewhere
#   OUT      build output path (default agi$(EXE))
#   VERSION  version stamped into the binary; defaults to the nearest git tag
#            (bare when HEAD is the tag and the tree is clean, otherwise
#            <tag>+<commits>.g<sha>[.dirty]). Empty keeps the dev version, so
#            make VERSION= forces a dev build.

GO ?= go
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
DESTDIR ?=
EXE ?= $(if $(filter Windows_NT,$(OS)),.exe,)
OUT ?= agi$(EXE)
VERSION ?= $(shell (git describe --tags --long --match 'v[0-9]*' --dirty=.dirty 2>/dev/null) | sed -n 's/^v\(.*\)-0-g[0-9a-f]*$$/\1/p; s/^v\(.*\)-\([0-9][0-9]*\)-g\([0-9a-f]*\)\(.*\)$$/\1+\2.g\3\4/p')

VERSION_PKG = github.com/elvisgastelum/agent-config/internal/version
ALIASES = agent-config model-ladder

.PHONY: build install uninstall test clean

build:
	@ver='$(VERSION)'; flags='-s -w'; \
	if [ -n "$$ver" ]; then flags="$$flags -X $(VERSION_PKG).Version=$$ver"; fi; \
	echo "building agi $${ver:-dev}"; \
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$$flags" -o "$(OUT)" ./cmd/agi

ifeq ($(EXE),)

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 "$(OUT)" "$(DESTDIR)$(BINDIR)/agi$(EXE)"
	@for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name$(EXE)"; \
		ours=0; \
		if [ ! -e "$$link" ] && [ ! -L "$$link" ]; then \
			ours=1; \
		elif [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi$(EXE) ] || [ "$$target" = "$(BINDIR)/agi$(EXE)" ]; then ours=1; fi; \
		fi; \
		if [ "$$ours" = 1 ]; then \
			rm -f "$$link" && ln -s agi$(EXE) "$$link" || exit 1; \
		else \
			echo "warning: $$link exists and is not a link to agi; left it in place" >&2; \
		fi; \
	done
	@echo "installed agi and its aliases ($(ALIASES)) in $(DESTDIR)$(BINDIR)"

uninstall:
	@for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name$(EXE)"; \
		if [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi$(EXE) ] || [ "$$target" = "$(BINDIR)/agi$(EXE)" ]; then rm -f "$$link"; fi; \
		fi; \
	done
	@rm -f "$(DESTDIR)$(BINDIR)/agi$(EXE)"
	@echo "removed agi and its aliases from $(DESTDIR)$(BINDIR)"

else

# Windows: ln -s copies the file under Git Bash, so aliases are hard links.
# Ownership is decided before agi$(EXE) is replaced, while an alias that is a
# hard link still matches the installed binary.
install: build
	install -d "$(DESTDIR)$(BINDIR)"
	@installed="$(DESTDIR)$(BINDIR)/agi$(EXE)"; \
	owned=" "; \
	for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name$(EXE)"; \
		if [ ! -e "$$link" ] && [ ! -L "$$link" ]; then \
			owned="$$owned$$name "; \
		elif [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi$(EXE) ] || [ "$$target" = "$(BINDIR)/agi$(EXE)" ]; then owned="$$owned$$name "; fi; \
		elif [ "$$link" -ef "$$installed" ]; then \
			owned="$$owned$$name "; \
		fi; \
	done; \
	install -m 0755 "$(OUT)" "$$installed" || exit 1; \
	for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name$(EXE)"; \
		case "$$owned" in \
		*" $$name "*) rm -f "$$link" && ln -f "$$installed" "$$link" || exit 1;; \
		*) echo "warning: $$link exists and is not a link to agi; left it in place" >&2;; \
		esac; \
	done
	@echo "installed agi and its aliases ($(ALIASES)) in $(DESTDIR)$(BINDIR)"

uninstall:
	@installed="$(DESTDIR)$(BINDIR)/agi$(EXE)"; \
	for name in $(ALIASES); do \
		link="$(DESTDIR)$(BINDIR)/$$name$(EXE)"; \
		if [ -L "$$link" ]; then \
			target=$$(ls -l "$$link" | sed 's/.* -> //'); \
			if [ "$$target" = agi$(EXE) ] || [ "$$target" = "$(BINDIR)/agi$(EXE)" ]; then rm -f "$$link"; fi; \
		elif [ -e "$$link" ] && [ "$$link" -ef "$$installed" ]; then \
			rm -f "$$link"; \
		fi; \
	done; \
	rm -f "$$installed"
	@echo "removed agi and its aliases from $(DESTDIR)$(BINDIR)"

endif

test:
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -f "$(OUT)"
