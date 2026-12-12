# Add the topsailai-data command directory for login and interactive shells.
# This file is owned by the topsailai-data package, so the data CLI keeps its
# PATH entry independently of the topsailai core package.
#
# The directory is the product's own executable directory, not a source tree.
# It must match the install prefix in build/build.yaml and the path the service
# job executes; tests/packaging asserts that all three agree, because a PATH
# entry that names a different directory than the package installs into makes
# the command invisible while the package still reports success.
case ":${PATH}:" in
    *:/topsailai/bin:*) ;;
    *) PATH="/topsailai/bin:${PATH}" ;;
esac
export PATH
