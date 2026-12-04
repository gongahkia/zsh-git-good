#!/usr/bin/env zsh
emulate -L zsh
setopt errexit nounset pipefail
project=${0:A:h:h}
fixture=$(mktemp -d)
trap 'command rm -rf -- "$fixture"' EXIT
command mkdir "$fixture/bin"
export ZSH_GIT_GOOD_HELPER_MARKER="$fixture/helper-launched"
cat > "$fixture/bin/zsh-git-good" <<'SH'
#!/bin/sh
: > "$ZSH_GIT_GOOD_HELPER_MARKER"
exit 99
SH
command chmod 755 "$fixture/bin/zsh-git-good"
path=("$fixture/bin" $path)
source "${ZSH_AUTOSUGGESTIONS_SOURCE:?}"
typeset -g ZSH_GIT_GOOD_CYCLE_KEYBINDING='^Xg'
typeset -ga ZSH_GIT_GOOD_CYCLE_KEYMAPS=(emacs viins)
before_emacs=$(bindkey -M emacs '^Xg')
before_vi=$(bindkey -M viins '^Xg')
source "$project/zsh-git-good.plugin.zsh"
source "$project/zsh-git-good.plugin.zsh"
[[ ${#${(M)ZSH_AUTOSUGGEST_STRATEGY:#git-good}} == 1 ]]
bindkey -e
bindkey -M main '^@' autosuggest-accept
_zsh_autosuggest_bind_widgets
bindings=$(zsh_git_good_bindings)
[[ $bindings == *'"^@" (autosuggest-accept)'* && $bindings == *'"^F" (forward-char)'* ]]
[[ $bindings == *'Cycle (main): ^Xg'* ]]
_ZSH_GIT_GOOD_SPINNER_DISPLAY=' /'
POSTDISPLAY=' /'
! _zsh_git_good_check_visible
[[ -z $POSTDISPLAY ]]
_zsh_git_good_spinner_stop
(
  BUFFER='git commit -m'
  CURSOR=${#BUFFER}
  POSTDISPLAY=" 'old message'"
  _zsh_git_good_original_modify() {
    BUFFER+=' '
    CURSOR=${#BUFFER}
    POSTDISPLAY=${POSTDISPLAY# }
  }
  _zsh_autosuggest_fetch() { refreshed=yes; }
  zle() { return 0; }
  typeset ZSH_AUTOSUGGEST_USE_ASYNC=1 _ZSH_GIT_GOOD_SPINNER_ENABLED=1
  typeset -a _ZSH_GIT_GOOD_RATTLE_FRAMES=('⣾' '⣷')
  refreshed=no
  _zsh_git_good_autosuggest_modify self-insert
  [[ $refreshed == yes ]]
  [[ $POSTDISPLAY == ' ⣾' && -z ${_ZSH_GIT_GOOD_SPINNER_FD:-} ]]
  ! _zsh_git_good_check_visible
  [[ -z $POSTDISPLAY ]]
  _zsh_git_good_spinner_stop
  refreshed=no
  POSTDISPLAY=" 'old message'"
  _zsh_git_good_autosuggest_modify self-insert
  [[ $refreshed == no ]]
)
# An executable fixture catches `command` invocations, which bypass functions.
for buffer in 'echo hi' 'ls' 'gitstatus' 'g' ''; do
  suggestion=''
  _zsh_autosuggest_strategy_git-good "$buffer"
  [[ -z $suggestion ]]
done
[[ ! -e $ZSH_GIT_GOOD_HELPER_MARKER ]] || { print -u2 -- 'unrelated typing launched the helper'; exit 1 }
# Positive control: prove the fixture observes a supported command's launch.
_zsh_autosuggest_strategy_git-good 'git commit -m '
[[ -e $ZSH_GIT_GOOD_HELPER_MARKER ]] || { print -u2 -- 'helper fixture did not observe a supported fetch'; exit 1 }
for buffer in 'git commit -m ' $' \tgit\tcommit -m ' 'command git commit -m ' 'git --no-pager commit -m '; do
  _zsh_git_good_maybe_commit "$buffer"
done
[[ $(bindkey -M emacs '^Xg') == *zsh-git-good-cycle ]]
[[ $(bindkey -M viins '^Xg') == *zsh-git-good-cycle ]]
bindkey -M viins '^Xg' forward-char
[[ $(zsh_git_good_bindings --warnings) == *'Cycle key ^Xg in viins runs forward-char'* ]]
bindkey -M viins '^Xg' zsh-git-good-cycle
bindkey -N zgg-test-empty
bindkey -A zgg-test-empty main
[[ $(zsh_git_good_bindings --warnings) == *'No autosuggestions accept key recognized in the main keymap'* ]]
bindkey -A emacs main
bindkey -D zgg-test-empty
zsh_git_good_unload
[[ $(bindkey -M emacs '^Xg') == "$before_emacs" ]]
[[ $(bindkey -M viins '^Xg') == "$before_vi" ]]
# Automatic selection leaves occupied keys alone in every configured keymap.
ZSH_GIT_GOOD_CYCLE_KEYBINDING=auto
bindkey -M emacs '^X^G' forward-char
source "$project/zsh-git-good.plugin.zsh"
[[ $_ZSH_GIT_GOOD_CYCLE_KEY == '^Xj' ]]
[[ $(bindkey -M emacs '^X^G') == *' forward-char' ]]
[[ $(bindkey -M viins '^Xj') == *' zsh-git-good-cycle' ]]
zsh_git_good_unload
ZSH_GIT_GOOD_CYCLE_KEYBINDING='^X^G'
source "$project/zsh-git-good.plugin.zsh"
[[ $(zsh_git_good_bindings --warnings) == *'Cycle key ^X^G in emacs replaced forward-char'* ]]
zsh_git_good_unload
[[ $(bindkey -M emacs '^X^G') == *' forward-char' ]]
# Reload and disabled cycling must also unload cleanly.
ZSH_GIT_GOOD_CYCLE_KEYBINDING=none
source "$project/zsh-git-good.plugin.zsh"
zsh_git_good_unload
print 'shell contract: ok'
