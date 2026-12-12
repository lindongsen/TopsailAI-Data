# topsailai_data repository Makefile
#
# The repository is the release unit: one repository, one product, one version,
# one tag. This file exists so `make release` runs from the repository root,
# where VERSION lives, instead of only from the module directory.
#
# It forwards every target to the module Makefile and holds no build logic of
# its own. The build logic stays in src/topsailai_data/Makefile because it
# depends on paths relative to that directory (build/, scripts/, tests/ and
# $(CURDIR)); moving it here would break those paths, and duplicating it here
# would give one build two definitions that drift apart.
#
# The module directory is derived from this file's own location rather than from
# the working directory, so the forwarding works when make is invoked from the
# root, from a subdirectory, or with -f and an absolute path.

MODULE_DIR := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))/src/topsailai_data

# The default goal is the module's default goal, so a bare `make` at the root
# builds exactly what a bare `make` in the module directory builds.
.DEFAULT_GOAL := build

# Every target is forwarded, including targets added to the module Makefile
# later, so this file never needs a matching edit. $(MAKE) is used rather than a
# literal `make` so the job server and the -n / -t / -k flags reach the
# sub-make: under `make -n` this recipe line is executed, but the sub-make
# inherits -n and only prints its recipes, so a dry run stays a dry run.
#
# Command-line variables are passed to the sub-make automatically, so
# `make release REVISION=2` at the root reaches the module unchanged.
%:
	@$(MAKE) --no-print-directory -C $(MODULE_DIR) $@
