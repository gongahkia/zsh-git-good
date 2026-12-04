# zsh-git-good is intentionally a strategy provider, not a git wrapper.

if (( ! ${+functions[_zsh_autosuggest_fetch_suggestion]} || ! ${+functions[_zsh_autosuggest_suggest]} ||
      ! ${+functions[_zsh_autosuggest_accept]} || ! ${+functions[_zsh_autosuggest_partial_accept]} ||
      ! ${+functions[_zsh_autosuggest_execute]} )); then
  typeset -g ZSH_GIT_GOOD_DEPENDENCY_ERROR='zsh-git-good requires zsh-autosuggestions; source it before zsh-git-good.plugin.zsh'
  print -u2 -- "$ZSH_GIT_GOOD_DEPENDENCY_ERROR"
  return 0
fi

if (( ${+_ZSH_GIT_GOOD_LOADED} )); then
  return 0
fi
typeset -g _ZSH_GIT_GOOD_LOADED=1
typeset -g ZSH_GIT_GOOD_PLUGIN_CONTRACT=4

typeset -g ZSH_GIT_GOOD_CYCLE=${ZSH_GIT_GOOD_CYCLE:-0}
if (( ! ${+ZSH_GIT_GOOD_CYCLE_KEYBINDING} )); then
  ZSH_GIT_GOOD_CYCLE_KEYBINDING="$(command zsh-git-good config cycle-keybinding 2>/dev/null || true)"
  [[ -n $ZSH_GIT_GOOD_CYCLE_KEYBINDING ]] || ZSH_GIT_GOOD_CYCLE_KEYBINDING=auto
fi

if (( ! ${+ZSH_GIT_GOOD_CYCLE_KEYMAPS} )); then
  typeset -ga ZSH_GIT_GOOD_CYCLE_KEYMAPS
  ZSH_GIT_GOOD_CYCLE_KEYMAPS=("${(@f)$(command zsh-git-good config cycle-keymaps 2>/dev/null || true)}")
  [[ -n ${ZSH_GIT_GOOD_CYCLE_KEYMAPS[1]:-} ]] || ZSH_GIT_GOOD_CYCLE_KEYMAPS=(emacs viins)
fi

# Only prefilter obvious unrelated commands; Go owns the authoritative parser.
_zsh_git_good_maybe_commit() {
  emulate -L zsh
  setopt extendedglob
  local text=${1##[[:space:]]#}
  [[ $text == git[[:space:]]* || $text == command[[:space:]]* ]]
}

_zsh_autosuggest_strategy_git-good() {
  emulate -L zsh
  [[ ${ZSH_GIT_GOOD_DISABLED:-0} == 1 ]] && return 0
  [[ ${_ZSH_GIT_GOOD_SCOPE_REQUIRED:-0} == 1 && ${_ZSH_GIT_GOOD_SCOPE_PWD:-} != "$PWD" ]] && return 0
  _zsh_git_good_maybe_commit "$1" || return 0
  local -a arguments
  arguments=(suggest --cwd "$PWD" --buffer "$1" --cycle "${ZSH_GIT_GOOD_CYCLE:-0}")
  (( ${funcstack[(Ie)_zsh_autosuggest_fetch_suggestion]} )) && arguments+=(--shell-token)
  [[ ${ZSH_GIT_GOOD_CYCLING:-0} == 1 ]] && arguments+=(--no-start)
  local result
  result="$(command zsh-git-good "${arguments[@]}" 2>/dev/null)" || return 0
  [[ $result == "$1"* ]] || return 0
  typeset -g suggestion="$result"
}

# The autosuggestions subprocess returns only text. Carry the exact staged
# identity alongside it and remove the token before giving text to ZLE.
_zsh_git_good_autosuggest_suggest() {
  emulate -L zsh
  setopt extendedglob
  local value=$1 fingerprint=${1##*$'\x1f'}
  unset _ZSH_GIT_GOOD_RENDERED
  if [[ $value == *$'\x1f'* && ${#fingerprint} == 64 && $fingerprint == [0-9a-f]## ]]; then
    local rendered=${value%$'\x1f'*}
    if [[ -n $BUFFER && $rendered == "$BUFFER"* ]]; then
      typeset -g _ZSH_GIT_GOOD_RENDERED="$value"
      value=$rendered
    else
      value=''
    fi
  fi
  _zsh_git_good_original_suggest "$value"
}

_zsh_git_good_check_visible() {
  [[ -n ${_ZSH_GIT_GOOD_RENDERED:-} && -n ${POSTDISPLAY:-} ]] || return 0
  local rendered=${_ZSH_GIT_GOOD_RENDERED%$'\x1f'*} verified
  if [[ ${ZSH_GIT_GOOD_DISABLED:-0} != 1 && "$BUFFER$POSTDISPLAY" == "$rendered" ]]; then
    verified="$(command zsh-git-good suggest --no-start --cwd "$PWD" --buffer "$BUFFER" --verify "$_ZSH_GIT_GOOD_RENDERED" 2>/dev/null)" || verified=''
    [[ $verified == "$rendered" ]] && return 0
  fi
  POSTDISPLAY=''
  unset _ZSH_GIT_GOOD_RENDERED
  return 1
}

_zsh_git_good_autosuggest_accept() {
  local end=$#BUFFER
  [[ $KEYMAP == vicmd ]] && (( end -= 1 ))
  if (( CURSOR == end )); then
    _zsh_git_good_check_visible || true
  fi
  _zsh_git_good_original_accept "$@"
}

_zsh_git_good_autosuggest_partial_accept() {
  _zsh_git_good_check_visible || true
  _zsh_git_good_original_partial_accept "$@"
}

_zsh_git_good_autosuggest_execute() {
  _zsh_git_good_check_visible || return 0
  _zsh_git_good_original_execute "$@"
}

_zsh_git_good_autosuggest_hooks() {
  local action upstream wrapper saved
  for action in suggest accept partial_accept execute; do
    upstream="_zsh_autosuggest_$action"
    wrapper="_zsh_git_good_autosuggest_$action"
    saved="_zsh_git_good_original_$action"
    if [[ $1 == install ]]; then
      functions -c "$upstream" "$saved"
      functions -c "$wrapper" "$upstream"
    else
      if [[ $functions[$upstream] == $functions[$wrapper] ]]; then
        functions -c "$saved" "$upstream"
        unfunction "$saved"
      fi
    fi
  done
}

_zsh_git_good_activity_classify() {
  emulate -L zsh
  case "$1" in
    (git\ commit*|command\ git\ commit*) print -r -- git-commit ;;
    (git\ add*|git\ rm*|git\ restore\ --staged*|git\ reset*|command\ git\ add*|command\ git\ rm*|command\ git\ restore\ --staged*|command\ git\ reset*) print -r -- git-index ;;
    (go\ test*|go\ vet*|cargo\ test*|pytest*|python\ -m\ pytest*|make\ test*|npm\ test*|pnpm\ test*|yarn\ test*) print -r -- test ;;
    (go\ build*|cargo\ build*|make|make\ all*|npm\ run\ build*|pnpm\ run\ build*|yarn\ build*) print -r -- build ;;
  esac
}

_zsh_git_good_activity_emit() {
  emulate -L zsh
  local kind=$1 class=$2
  shift 2
  local -a arguments
  arguments=(activity emit --cwd "$PWD" --source shell --kind "$kind" --sensitivity private --data "class=$class")
  local value
  for value in "$@"; do
    arguments+=(--data "$value")
  done
  { command zsh-git-good "${arguments[@]}" >/dev/null 2>&1 &! }
}

_zsh_git_good_activity_preexec() {
  emulate -L zsh
  [[ ${ZSH_GIT_GOOD_DISABLED:-0} == 1 ]] && return 0
  case "$1" in
    (zsh-git-good\ control\ *|command\ zsh-git-good\ control\ *|zsh-git-good\ enable*|command\ zsh-git-good\ enable*)
      unset _ZSH_GIT_GOOD_SCOPE_PWD ;;
  esac
  local class
  class="$(_zsh_git_good_activity_classify "$1")"
  [[ -n $class ]] || return 0
  typeset -g ZSH_GIT_GOOD_ACTIVITY_CLASS="$class"
  typeset -g ZSH_GIT_GOOD_ACTIVITY_STARTED="$SECONDS"
  _zsh_git_good_activity_emit shell.command_started "$class"
  if [[ $class == git-commit ]]; then
    _zsh_git_good_learning_prepare
  fi
  return 0
}

_zsh_git_good_learning_prepare() {
  { command zsh-git-good learning prepare --cwd "$PWD" >/dev/null 2>&1 &! }
}

_zsh_git_good_learning_commit() {
  [[ ${ZSH_GIT_GOOD_LEARNING_COMMIT:-0} == 1 ]] || return 0
  unset ZSH_GIT_GOOD_LEARNING_COMMIT
  { command zsh-git-good learning commit --cwd "$PWD" >/dev/null 2>&1 &! }
}

_zsh_git_good_activity_finish() {
  emulate -L zsh
  local exit_status=$1 class=${ZSH_GIT_GOOD_ACTIVITY_CLASS:-}
  [[ -n $class && -n ${ZSH_GIT_GOOD_ACTIVITY_STARTED:-} ]] || return 0
  integer duration_ms
  (( duration_ms = (SECONDS - ZSH_GIT_GOOD_ACTIVITY_STARTED) * 1000 ))
  (( duration_ms < 0 )) && duration_ms=0
  _zsh_git_good_activity_emit shell.command_finished "$class" "status=$exit_status" "duration_ms=$duration_ms"
  if (( exit_status == 0 )) && [[ $class == git-commit ]]; then
    typeset -g ZSH_GIT_GOOD_ACTIVITY_GIT_COMMIT=1
    typeset -g ZSH_GIT_GOOD_LEARNING_COMMIT=1
  fi
  case "$class" in
    (test) _zsh_git_good_activity_emit test.completed "$class" "status=$exit_status" "duration_ms=$duration_ms" ;;
    (build) _zsh_git_good_activity_emit build.completed "$class" "status=$exit_status" "duration_ms=$duration_ms" ;;
  esac
  unset ZSH_GIT_GOOD_ACTIVITY_CLASS ZSH_GIT_GOOD_ACTIVITY_STARTED
}

_zsh_git_good_activity_git_state() {
  local -a arguments
  arguments=(activity git-state --cwd "$PWD")
  if [[ ${ZSH_GIT_GOOD_ACTIVITY_GIT_COMMIT:-0} == 1 ]]; then
    arguments+=(--commit)
  fi
  unset ZSH_GIT_GOOD_ACTIVITY_GIT_COMMIT
  { command zsh-git-good "${arguments[@]}" >/dev/null 2>&1 &! }
}

_zsh_git_good_observe() {
  local exit_status=$?
  unset _ZSH_GIT_GOOD_RENDERED
  if [[ ${ZSH_GIT_GOOD_DISABLED:-0} == 1 ]]; then
    unset ZSH_GIT_GOOD_ACTIVITY_CLASS ZSH_GIT_GOOD_ACTIVITY_STARTED ZSH_GIT_GOOD_ACTIVITY_GIT_COMMIT ZSH_GIT_GOOD_LEARNING_COMMIT
    return 0
  fi
  if [[ -o interactive && -t 0 && -t 2 ]]; then
    typeset -g _ZSH_GIT_GOOD_SCOPE_REQUIRED=1
  fi
  if [[ ${_ZSH_GIT_GOOD_SCOPE_REQUIRED:-0} == 1 && ${_ZSH_GIT_GOOD_SCOPE_PWD:-} != "$PWD" ]]; then
    local scope
    scope="$(command zsh-git-good control prompt --cwd "$PWD" </dev/tty)" || return 0
    [[ $scope == ready ]] || return 0
    typeset -g _ZSH_GIT_GOOD_SCOPE_PWD="$PWD"
  fi
  _zsh_git_good_activity_finish "$exit_status"
  _zsh_git_good_activity_git_state
  _zsh_git_good_learning_commit
  typeset -g ZSH_GIT_GOOD_CYCLE=0
  { command zsh-git-good observe --cwd "$PWD" >/dev/null 2>&1 &! }
}

_zsh_git_good_commit_context() {
  [[ $BUFFER == git\ commit\ * || $BUFFER == command\ git\ commit\ * ]] || return 1
  [[ $BUFFER != *'--amend'* && $BUFFER != *'--fixup'* && $BUFFER != *'--squash'* ]]
}

_zsh_git_good_cycle_widget() {
  emulate -L zsh
  _zsh_git_good_commit_context || return 0
  typeset -g ZSH_GIT_GOOD_CYCLE=$(( ${ZSH_GIT_GOOD_CYCLE:-0} + 1 ))
  typeset -g ZSH_GIT_GOOD_CYCLING=1
  _zsh_autosuggest_fetch
  unset ZSH_GIT_GOOD_CYCLING
}

_zsh_git_good_bind_cycle() {
  local binding keymap key=${ZSH_GIT_GOOD_CYCLE_KEYBINDING:-none}
  if [[ $key == auto ]]; then
    key=none
    local choice
    for choice in '^X^G' '^Xj' '^X,'; do
      for keymap in "${ZSH_GIT_GOOD_CYCLE_KEYMAPS[@]}"; do
        binding="$(bindkey -M "$keymap" "$choice" 2>/dev/null)" || continue 2
        [[ $binding == *' undefined-key' ]] || continue 2
      done
      key=$choice
      break
    done
  fi
  typeset -g _ZSH_GIT_GOOD_CYCLE_KEY="$key"
  [[ $key == none ]] && return 0
  typeset -gA _ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS
  zle -N zsh-git-good-cycle _zsh_git_good_cycle_widget
  for keymap in "${ZSH_GIT_GOOD_CYCLE_KEYMAPS[@]}"; do
    [[ $keymap == emacs || $keymap == viins || $keymap == vicmd ]] || continue
    binding="$(bindkey -M "$keymap" "$key" 2>/dev/null)" || continue
    _ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS[$keymap]="${binding##* }"
    bindkey -M "$keymap" "$key" zsh-git-good-cycle
  done
}

zsh_git_good_unload() {
  emulate -L zsh
  autoload -Uz add-zsh-hook
  add-zsh-hook -d precmd _zsh_git_good_observe
  add-zsh-hook -d preexec _zsh_git_good_activity_preexec
  ZSH_AUTOSUGGEST_STRATEGY=(${ZSH_AUTOSUGGEST_STRATEGY:#git-good})
  if (( ${+_ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS} )); then
    local keymap
    for keymap in "${(@k)_ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS}"; do
      if [[ $(bindkey -M "$keymap" "$_ZSH_GIT_GOOD_CYCLE_KEY") == *' zsh-git-good-cycle' ]]; then
        bindkey -M "$keymap" "$_ZSH_GIT_GOOD_CYCLE_KEY" "${_ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS[$keymap]}"
      fi
    done
  fi
  _zsh_git_good_autosuggest_hooks remove
  unset _ZSH_GIT_GOOD_LOADED _ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS _ZSH_GIT_GOOD_CYCLE_KEY ZSH_GIT_GOOD_PLUGIN_CONTRACT _ZSH_GIT_GOOD_RENDERED
  unset _ZSH_GIT_GOOD_SCOPE_REQUIRED _ZSH_GIT_GOOD_SCOPE_PWD
  zle -D zsh-git-good-cycle 2>/dev/null
  unset ZSH_GIT_GOOD_ACTIVITY_CLASS ZSH_GIT_GOOD_ACTIVITY_STARTED ZSH_GIT_GOOD_ACTIVITY_GIT_COMMIT ZSH_GIT_GOOD_LEARNING_COMMIT
  unfunction _zsh_git_good_maybe_commit _zsh_autosuggest_strategy_git-good _zsh_git_good_activity_classify _zsh_git_good_activity_emit _zsh_git_good_activity_preexec _zsh_git_good_learning_prepare _zsh_git_good_learning_commit _zsh_git_good_activity_finish _zsh_git_good_activity_git_state _zsh_git_good_observe _zsh_git_good_commit_context _zsh_git_good_cycle_widget _zsh_git_good_bind_cycle
  unfunction _zsh_git_good_autosuggest_hooks _zsh_git_good_autosuggest_suggest _zsh_git_good_autosuggest_accept _zsh_git_good_autosuggest_partial_accept _zsh_git_good_autosuggest_execute _zsh_git_good_check_visible
}

ZSH_AUTOSUGGEST_STRATEGY=(git-good "${ZSH_AUTOSUGGEST_STRATEGY[@]}")
_zsh_git_good_autosuggest_hooks install
autoload -Uz add-zsh-hook
add-zsh-hook precmd _zsh_git_good_observe
add-zsh-hook preexec _zsh_git_good_activity_preexec
_zsh_git_good_bind_cycle
