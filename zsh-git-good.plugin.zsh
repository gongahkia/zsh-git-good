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
typeset -g ZSH_GIT_GOOD_PLUGIN_CONTRACT=5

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
  if (( ${funcstack[(Ie)_zsh_autosuggest_fetch_suggestion]} )); then
    arguments+=(--shell-token)
    [[ ${_ZSH_GIT_GOOD_SPINNER_ENABLED:-0} == 1 ]] && arguments+=(--show-pending)
  fi
  [[ ${ZSH_GIT_GOOD_CYCLING:-0} == 1 ]] && arguments+=(--no-start)
  local result
  result="$(command zsh-git-good "${arguments[@]}" 2>/dev/null)" || return 0
  [[ $result == "$1"* ]] || return 0
  typeset -g suggestion="$result"
}

_zsh_git_good_spinner_stop() {
  if [[ -n ${_ZSH_GIT_GOOD_SPINNER_FD:-} ]]; then
    zle -F "$_ZSH_GIT_GOOD_SPINNER_FD" 2>/dev/null || true
    builtin exec {_ZSH_GIT_GOOD_SPINNER_FD}<&-
  fi
  if [[ -n ${_ZSH_GIT_GOOD_SPINNER_DISPLAY:-} && ${POSTDISPLAY:-} == "$_ZSH_GIT_GOOD_SPINNER_DISPLAY" ]]; then
    POSTDISPLAY=''
  fi
  unset _ZSH_GIT_GOOD_SPINNER_FD _ZSH_GIT_GOOD_SPINNER_DISPLAY _ZSH_GIT_GOOD_SPINNER_STEP
  unset _ZSH_GIT_GOOD_SPINNER_BUFFER _ZSH_GIT_GOOD_SPINNER_CWD _ZSH_GIT_GOOD_SPINNER_FINGERPRINT
}

_zsh_git_good_spinner_frame() {
  (( ${#_ZSH_GIT_GOOD_RATTLE_FRAMES} )) || return 0
  local step=$(( ${_ZSH_GIT_GOOD_SPINNER_STEP:-0} % ${#_ZSH_GIT_GOOD_RATTLE_FRAMES} + 1 ))
  typeset -g _ZSH_GIT_GOOD_SPINNER_STEP=$step
  # Leave the cell under the terminal cursor blank.
  typeset -g _ZSH_GIT_GOOD_SPINNER_DISPLAY=" ${_ZSH_GIT_GOOD_RATTLE_FRAMES[$step]}"
  POSTDISPLAY="$_ZSH_GIT_GOOD_SPINNER_DISPLAY"
}

_zsh_git_good_spinner_response() {
  emulate -L zsh
  [[ $1 == "${_ZSH_GIT_GOOD_SPINNER_FD:-}" ]] || return 0
  if [[ $BUFFER != "$_ZSH_GIT_GOOD_SPINNER_BUFFER" || $PWD != "$_ZSH_GIT_GOOD_SPINNER_CWD" ||
        $CURSOR != ${#BUFFER} || ${ZSH_GIT_GOOD_DISABLED:-0} == 1 ]] ||
     (( ${+_ZSH_AUTOSUGGEST_DISABLED} )); then
    _zsh_autosuggest_highlight_reset
    _zsh_git_good_spinner_stop
    _zsh_autosuggest_highlight_apply
    zle -R
    return 0
  fi
  local update
  _zsh_autosuggest_highlight_reset
  if ! IFS='' read -r -u "$1" update; then
    _zsh_git_good_spinner_stop
    local ZSH_GIT_GOOD_CYCLING=1
    _zsh_autosuggest_fetch
  elif [[ $update == loading ]]; then
    _zsh_git_good_spinner_frame
  else
    local fingerprint=$_ZSH_GIT_GOOD_SPINNER_FINGERPRINT
    _zsh_git_good_spinner_stop
    if [[ $update == "$BUFFER"*$'\x1f'"$fingerprint" ]]; then
      zle autosuggest-suggest -- "$update"
      return 0
    fi
  fi
  _zsh_autosuggest_highlight_apply
  zle -R
}

# The autosuggestions subprocess returns only text. Carry the exact staged
# identity alongside it and remove the token before giving text to ZLE.
_zsh_git_good_autosuggest_suggest() {
  emulate -L zsh
  setopt extendedglob
  local value=$1 fingerprint=${1##*$'\x1f'}
  _zsh_git_good_spinner_stop
  unset _ZSH_GIT_GOOD_RENDERED
  if [[ $value == *$'\x1f'loading:* ]]; then
    POSTDISPLAY=''
    if [[ ${fingerprint#loading:} == [0-9a-f]## && ${#fingerprint} == 72 &&
          $value == "$BUFFER"$'\x1f'"$fingerprint" && $CURSOR == ${#BUFFER} &&
          ${_ZSH_GIT_GOOD_SPINNER_ENABLED:-0} == 1 ]] && zle; then
      typeset -g _ZSH_GIT_GOOD_SPINNER_BUFFER="$BUFFER" _ZSH_GIT_GOOD_SPINNER_CWD="$PWD"
      typeset -g _ZSH_GIT_GOOD_SPINNER_FINGERPRINT="${fingerprint#loading:}"
      builtin exec {_ZSH_GIT_GOOD_SPINNER_FD}< <(
        command zsh-git-good suggest --cwd "$PWD" --buffer "$BUFFER" --no-start --shell-token \
          --follow-pending "${fingerprint#loading:}" 2>/dev/null
      )
      if zle -F -w "$_ZSH_GIT_GOOD_SPINNER_FD" _zsh_git_good_spinner_response; then
        _zsh_git_good_spinner_frame
      else
        _zsh_git_good_spinner_stop
      fi
    fi
    return 0
  fi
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
  if [[ -n ${_ZSH_GIT_GOOD_SPINNER_DISPLAY:-} && $POSTDISPLAY == "$_ZSH_GIT_GOOD_SPINNER_DISPLAY" ]]; then
    POSTDISPLAY=''
    return 1
  fi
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

_zsh_git_good_autosuggest_modify() {
  local previous_buffer=$BUFFER history_tail='' was_loading=0
  if [[ -n ${_ZSH_GIT_GOOD_SPINNER_FD:-} || -n ${_ZSH_GIT_GOOD_SPINNER_DISPLAY:-} ]]; then
    was_loading=1
    _zsh_git_good_spinner_stop
  elif [[ -z ${_ZSH_GIT_GOOD_RENDERED:-} ]]; then
    history_tail=$POSTDISPLAY
  fi
  _zsh_git_good_original_modify "$@"
  local result=$?

  if [[ $BUFFER != "$previous_buffer" &&
        $CURSOR == ${#BUFFER} && ${ZSH_GIT_GOOD_DISABLED:-0} != 1 ]] &&
     (( ! ${+_ZSH_AUTOSUGGEST_DISABLED} )); then
    emulate -L zsh
    local MATCH MBEGIN MEND
    local -a match mbegin mend
    local empty_message="^[[:blank:]]*(command[[:blank:]]+)?git[[:blank:]]+commit[[:blank:]]+(.+[[:blank:]]+)?((-[a-zA-Z]*m|--message)[[:blank:]]+|--message=)['\"]?$"
    if [[ $BUFFER =~ $empty_message ]] && { (( was_loading )) || [[ ! $previous_buffer =~ $empty_message ]]; }; then
      # Upstream skips the fetch while typing matching history. Start one
      # here, then show the first frame before the helper's initial lookup.
      if [[ -n $history_tail && $BUFFER == "$previous_buffer"* &&
            $history_tail == "${BUFFER:${#previous_buffer}}"* ]]; then
        _zsh_autosuggest_fetch
      fi
      if [[ ${_ZSH_GIT_GOOD_SPINNER_ENABLED:-0} == 1 &&
            ( -z ${ZSH_AUTOSUGGEST_BUFFER_MAX_SIZE:-} || ${#BUFFER} -le $ZSH_AUTOSUGGEST_BUFFER_MAX_SIZE ) ]] &&
         [[ ${_ZSH_GIT_GOOD_SCOPE_REQUIRED:-0} != 1 || ${_ZSH_GIT_GOOD_SCOPE_PWD:-} == "$PWD" ]] &&
         (( ${+ZSH_AUTOSUGGEST_USE_ASYNC} )) && zle; then
        POSTDISPLAY=''
        _zsh_git_good_spinner_frame
      fi
    fi
  fi
  return $result
}

_zsh_git_good_autosuggest_execute() {
  _zsh_git_good_check_visible || return 0
  _zsh_git_good_original_execute "$@"
}

_zsh_git_good_autosuggest_hooks() {
  local action upstream wrapper saved
  for action in suggest accept partial_accept execute modify; do
    upstream="_zsh_autosuggest_$action"
    wrapper="_zsh_git_good_autosuggest_$action"
    saved="_zsh_git_good_original_$action"
    (( ${+functions[$upstream]} )) || continue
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

zsh_git_good_bindings() {
  emulate -L zsh
  local mode=${1:-report} cycle=${_ZSH_GIT_GOOD_CYCLE_KEY:-none}
  local line listing widget handler keymap binding previous
  local -a accept_keys warnings
  zmodload -i zsh/zleparameter || return 1
  listing="$(builtin bindkey -M main)" || return 1
  for line in "${(@f)listing}"; do
    widget=${line##* }
    [[ -n $widget ]] || continue
    handler=${widgets[$widget]-}
    if [[ $widget == autosuggest-accept && $handler == user:_zsh_autosuggest_widget_accept ]] ||
       [[ $handler == user:_zsh_autosuggest_bound_* &&
          ${functions[${handler#user:}]-} == *'_zsh_autosuggest_widget_accept '* ]]; then
      accept_keys+=("${line% *} ($widget)")
    fi
  done
  if (( ${#accept_keys} == 0 )); then
    warnings+=("No autosuggestions accept key recognized in the main keymap. Use bindkey -M main to inspect it.")
  elif [[ $mode != --warnings ]]; then
    print -r -- "Accept (main): ${(j:, :)accept_keys}"
  fi

  if [[ $cycle == none ]]; then
    if [[ ${ZSH_GIT_GOOD_CYCLE_KEYBINDING:-none} == auto ]]; then
      warnings+=("No automatic cycle shortcut is free in every configured keymap.")
    elif [[ $mode != --warnings ]]; then
      print -r -- 'Cycle: disabled'
    fi
  else
    for keymap in "${ZSH_GIT_GOOD_CYCLE_KEYMAPS[@]}" main; do
      binding="$(builtin bindkey -M "$keymap" "$cycle" 2>/dev/null)" || continue
      widget=${binding##* }
      if [[ $widget != zsh-git-good-cycle ]]; then
        warnings+=("Cycle key $cycle in $keymap runs $widget. Choose another zsh.cycle_keybinding or check later bindkey commands.")
      elif [[ $mode != --warnings ]]; then
        print -r -- "Cycle ($keymap): $cycle"
      fi
      previous=${_ZSH_GIT_GOOD_CYCLE_ORIGINAL_WIDGETS[$keymap]-}
      if [[ -n $previous && $previous != undefined-key && $previous != zsh-git-good-cycle ]]; then
        warnings+=("Cycle key $cycle in $keymap replaced $previous. Set zsh.cycle_keybinding to auto to choose a free shortcut.")
      fi
    done
  fi
  for line in "${warnings[@]}"; do
    print -r -- "zsh-git-good: $line"
  done
}

_zsh_git_good_warn_bindings() {
  add-zsh-hook -d precmd _zsh_git_good_warn_bindings
  if [[ -o interactive && -t 2 && ${ZSH_GIT_GOOD_DISABLED:-0} != 1 ]]; then
    zsh_git_good_bindings --warnings >&2 || true
  fi
  return 0
}

zsh_git_good_unload() {
  emulate -L zsh
  autoload -Uz add-zsh-hook
  add-zsh-hook -d precmd _zsh_git_good_observe
  add-zsh-hook -d precmd _zsh_git_good_warn_bindings
  add-zsh-hook -d preexec _zsh_git_good_activity_preexec
  if [[ ${_ZSH_GIT_GOOD_SPINNER_ENABLED:-0} == 1 ]]; then
    _zsh_git_good_spinner_stop
    add-zle-hook-widget -d line-finish _zsh_git_good_spinner_stop
    zle -D _zsh_git_good_spinner_response 2>/dev/null
    unset _ZSH_GIT_GOOD_SPINNER_ENABLED _ZSH_GIT_GOOD_RATTLE_FRAMES
  fi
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
  unfunction _zsh_git_good_autosuggest_modify
  unfunction zsh_git_good_bindings _zsh_git_good_warn_bindings
  unfunction _zsh_git_good_spinner_stop _zsh_git_good_spinner_frame _zsh_git_good_spinner_response
}

ZSH_AUTOSUGGEST_STRATEGY=(git-good "${ZSH_AUTOSUGGEST_STRATEGY[@]}")
_zsh_git_good_autosuggest_hooks install
autoload -Uz add-zsh-hook
add-zsh-hook precmd _zsh_git_good_warn_bindings
add-zsh-hook precmd _zsh_git_good_observe
add-zsh-hook preexec _zsh_git_good_activity_preexec
_zsh_git_good_bind_cycle
if [[ -o interactive ]] &&
   { (( ${+functions[add-zle-hook-widget]} )) || autoload -Uz +X add-zle-hook-widget 2>/dev/null; }; then
  zle -N _zsh_git_good_spinner_response
  if add-zle-hook-widget line-finish _zsh_git_good_spinner_stop; then
    typeset -g _ZSH_GIT_GOOD_SPINNER_ENABLED=1
    typeset -ga _ZSH_GIT_GOOD_RATTLE_FRAMES
    case "${ZSH_GIT_GOOD_RATTLE:-$(command zsh-git-good config rattle 2>/dev/null)}" in
      (rolling-line) _ZSH_GIT_GOOD_RATTLE_FRAMES=('/' '-' '\' '|' '\' '-') ;;
      (dots) _ZSH_GIT_GOOD_RATTLE_FRAMES=('.' '..' '...') ;;
      (balloon) _ZSH_GIT_GOOD_RATTLE_FRAMES=('.' 'o' 'O' 'o') ;;
      (none) _ZSH_GIT_GOOD_RATTLE_FRAMES=() ;;
      (*) _ZSH_GIT_GOOD_RATTLE_FRAMES=('⣾' '⣷' '⣯' '⣟' '⡿' '⢿' '⣻' '⣽') ;;
    esac
  fi
fi
