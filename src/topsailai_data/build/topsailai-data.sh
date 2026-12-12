# Add the topsailai-data command directory for login and interactive shells.
# This file is owned by the topsailai-data package, so the data CLI keeps its
# PATH entry independently of the topsailai core package.
case ":${PATH}:" in
    *:/TopsailAI/src/topsailai_data/bin:*) ;;
    *) PATH="/TopsailAI/src/topsailai_data/bin:${PATH}" ;;
esac
export PATH
