#!/usr/bin/env zsh

emulate -L zsh
setopt errexit nounset pipefail

[[ -n ${ZSH_GIT_GOOD_BIN:-} && -x $ZSH_GIT_GOOD_BIN ]] || { print -u2 -- 'ZSH_GIT_GOOD_BIN must name a built executable'; exit 1 }

project=${0:A:h:h}
autosuggestions=${ZSH_AUTOSUGGESTIONS_SOURCE:-/usr/share/zsh-autosuggestions/zsh-autosuggestions.zsh}
[[ -r $autosuggestions ]] || { print -u2 -- "zsh-autosuggestions source unavailable: $autosuggestions"; exit 1 }

root=$(mktemp -d)
trap 'command "$ZSH_GIT_GOOD_BIN" daemon stop >/dev/null 2>&1 || true; command rm -rf -- "$root"' EXIT
export ZSH_GIT_GOOD_RUNTIME_DIR="$root/runtime"
export ZSH_GIT_GOOD_CACHE_DIR="$root/cache"
export ZSH_GIT_GOOD_DATA_DIR="$root/data"
prefix="$root/installed plugin"
repo="$root/repository"

command git -C "$root" init -q -b main repository
print -r -- staged > "$repo/file.txt"
command git -C "$repo" add file.txt
command sh "$project/scripts/install.sh" --source "$project" --prefix "$prefix" >/dev/null

wait_ready() {
  local attempts=0
  until command "$prefix/bin/zsh-git-good" candidates --cwd "$repo" >/dev/null 2>&1; do
    (( attempts++ < 150 )) || { print -u2 -- 'candidate preparation timed out'; return 1 }
    sleep 0.02
  done
}

command "$prefix/bin/zsh-git-good" observe --cwd "$repo" >/dev/null
wait_ready

run_session() {
  zsh -dfc '
    emulate -L zsh
    setopt errexit nounset pipefail
    autosuggestions=$1
    prefix=$2
    repo=$3
    path=("$prefix/bin" $path)
    source "$autosuggestions"
    typeset -ga ZSH_AUTOSUGGEST_STRATEGY=(history)
    source "$prefix/share/zsh-git-good/zsh-git-good.plugin.zsh"
    [[ ${ZSH_AUTOSUGGEST_STRATEGY[1]} == git-good && ${ZSH_AUTOSUGGEST_STRATEGY[2]} == history ]] || exit 1
    cd "$repo"
    base="git commit -m "
    suggestion=""
    _zsh_autosuggest_strategy_git-good "$base"
    primary=$suggestion
    [[ -n $primary && $primary == "$base"* ]] || exit 1
    partial=${primary[1,$(( ${#base} + 7 ))]}
    suggestion=""
    _zsh_autosuggest_strategy_git-good "$partial"
    [[ $suggestion == "$primary" ]] || exit 1
    BUFFER=$base
    CURSOR=${#BUFFER}
    KEYMAP=main
    _zsh_autosuggest_fetch_suggestion "$base"
    _zsh_autosuggest_suggest "$suggestion"
    [[ $BUFFER$POSTDISPLAY == "$primary" && -n ${_ZSH_GIT_GOOD_RENDERED:-} ]] || exit 1
    _zsh_autosuggest_accept
    [[ $BUFFER == "$primary" ]] || exit 1
    # An untagged suggestion from another strategy keeps normal acceptance.
    BUFFER=$base
    CURSOR=${#BUFFER}
    _zsh_autosuggest_suggest "${base}history"
    [[ -z ${_ZSH_GIT_GOOD_RENDERED:-} ]] || exit 1
    _zsh_autosuggest_accept
    [[ $BUFFER == "${base}history" ]] || exit 1
    ZSH_GIT_GOOD_CYCLE=1
    suggestion=""
    _zsh_autosuggest_strategy_git-good "$base"
    [[ -n $suggestion && $suggestion != "$primary" ]] || exit 1
    zsh_git_good_unload
    [[ ${ZSH_AUTOSUGGEST_STRATEGY[(Ie)git-good]} == 0 ]] || exit 1
  ' zsh "$autosuggestions" "$prefix" "$repo"
}

run_session
run_session

zmodload zsh/zpty || { print -u2 -- 'zsh/zpty is unavailable'; exit 1 }
zmodload zsh/datetime
# The rendering assertion below expects xterm's bright-black escape sequence.
# CI may inherit TERM=dumb, which makes Zsh emit a different color sequence.
zpty -be dogfood-pty env TERM=xterm-256color zsh -dfi

pty_read_until() {
  local marker=$1 line
  local -F deadline=$(( EPOCHREALTIME + 8 ))
  REPLY=''
  while (( EPOCHREALTIME < deadline )); do
    if zpty -r -t dogfood-pty line; then
      REPLY+=$line
      [[ $REPLY == *"$marker"* ]] && return 0
    else
      sleep 0.02
    fi
  done
  print -u2 -- "PTY output did not contain $marker: $REPLY"
  return 1
}

zpty -w dogfood-pty 'trap - EXIT'
zpty -w dogfood-pty 'PS1="zsh-git-good-pty> "'
zpty -w dogfood-pty "path=(\"$prefix/bin\" \$path)"
command git -C "$root" init -q -b main declined
zpty -w dogfood-pty "cd \"$root/declined\""
zpty -w dogfood-pty "source \"$autosuggestions\""
zpty -w dogfood-pty 'typeset -ga ZSH_AUTOSUGGEST_STRATEGY=(history)'
zpty -w dogfood-pty 'bindkey -M emacs "^Xg" forward-char; ZSH_GIT_GOOD_CYCLE_KEYBINDING="^Xg"'
zpty -w dogfood-pty 'autoload -Uz +X add-zle-hook-widget'
zpty -w dogfood-pty "source \"$prefix/share/zsh-git-good/zsh-git-good.plugin.zsh\""
pty_read_until 'Ask once per repository'
[[ $REPLY == *$'\e[2J'*'░▀▀█░█▀▀░█░█'* ]] || {
  print -u2 -- 'the first interactive prompt did not clear the terminal and show the banner'
  exit 1
}
zpty -w -n dogfood-pty $'\e[A\e[B\r'
pty_read_until 'Skip this repository'
zpty -w -n dogfood-pty $'\r'
pty_read_until 'zsh-git-good-pty> '
[[ $REPLY == *'Cycle key ^Xg in emacs replaced forward-char'* ]] || {
  print -u2 -- 'the first interactive prompt did not report the occupied cycle key'
  exit 1
}
[[ $(command "$prefix/bin/zsh-git-good" control status --repo --cwd "$root/declined") == *'repository control: disabled'* ]]
zpty -w dogfood-pty "cd \"$repo\""
pty_read_until 'Skip this repository'
zpty -w -n dogfood-pty $'\e[A\r'
pty_read_until 'zsh-git-good-pty> '
zpty -w dogfood-pty 'zsh-git-good setup --wizard'
pty_read_until '  remove'
zpty -w -n dogfood-pty $'\r'
pty_read_until 'deterministic-baseline · Offline templates'
clear_screen=$'\e[H\e[2J'
[[ $REPLY == *"$clear_screen"*'░▀▀█░█▀▀░█░█'*'Provider'* && ${REPLY##*"$clear_screen"} != *'Setup action'* ]] || {
  print -u2 -- 'selecting Install did not open a fresh Provider page below the banner'
  exit 1
}
zpty -w -n dogfood-pty $'\x03'
pty_read_until 'zsh-git-good-pty> '
zpty -w dogfood-pty '[[ ${_ZSH_GIT_GOOD_SPINNER_ENABLED:-0} == 1 ]] && print -r -- __"SPINNER_HOOK_READY"__'
pty_read_until '__SPINNER_HOOK_READY__'
zpty -w dogfood-pty "capture_buffer() { print -r -- \"\$BUFFER\" > \"$root/accepted\"; }; zle -N capture_buffer; bindkey -e; bindkey '^Y' capture_buffer"
zpty -w dogfood-pty 'marker=__PTY_; marker+=READY__; print -r -- "$marker"'
pty_read_until '__PTY_READY__'
while zpty -r -t dogfood-pty _; do :; done
zpty -w -n dogfood-pty 'git commit -m '
sleep 0.2
pty_read_until $'\e[90m'
[[ $REPLY == *'git commit -m '* ]] || { print -u2 -- 'PTY session did not receive the commit buffer'; exit 1 }

print -r -- updated > "$repo/second.txt"
command git -C "$repo" add second.txt
stale=$(command "$prefix/bin/zsh-git-good" suggest --no-start --cwd "$repo" --buffer 'git commit -m ')
[[ -z $stale ]] || { print -u2 -- 'stale candidate appeared after staging change'; exit 1 }
zpty -w -n dogfood-pty $'\x06\x19'
for attempt in {1..100}; do
  [[ -s "$root/accepted" ]] && break
  sleep 0.02
done
[[ -s "$root/accepted" && $(<"$root/accepted") == 'git commit -m ' ]] || {
  print -u2 -- 'already displayed stale suggestion was accepted after external staging'
  exit 1
}
command "$prefix/bin/zsh-git-good" observe --cwd "$repo" >/dev/null
wait_ready
run_session

command sh "$project/scripts/uninstall.sh" --prefix "$prefix" >/dev/null
[[ ! -e "$prefix/bin/zsh-git-good" && ! -e "$prefix/share/zsh-git-good/zsh-git-good.plugin.zsh" ]] || {
  print -u2 -- 'clean uninstall left installed dogfood files'
  exit 1
}

print -- 'installed Zsh dogfood: ok'
