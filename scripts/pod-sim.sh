#!/bin/bash
# Win rate per pod deck, run in the hexdek-dev Docker container (Git Bash).
#   scripts/pod-sim.sh rates [games per table] [seed]   all 15 four-deck tables
#   scripts/pod-sim.sh log deckA,deckB,deckC,deckD [seed]   one game, readable log
# PLAN=0 turns Nelly's plan off, RULES=0 the table rules.
set -e
export MSYS_NO_PATHCONV=1
flags=""
[ "${RULES:-1}" = 1 ] && flags="$flags --table-rules"
[ "${PLAN:-1}" = 1 ] && flags="$flags --deck-plans"
docker start hexdek-dev >/dev/null
docker exec hexdek-dev bash -c 'mkdir -p /work/data/decks /src/data/pod-results && cp -r /src/internal /src/cmd /work/ && cp -r /src/data/decks/pod /work/data/decks/ && cd /work && go build -o /usr/local/bin/pod-sim ./cmd/hexdek-tournament && rm -rf /tmp/pod && mkdir /tmp/pod && cp -r data/decks/pod/* /tmp/pod/'
case "$1" in
rates)
  docker exec hexdek-dev bash -c "cd /work && pod-sim --decks /tmp/pod --round-robin --games ${2:-100} --seed ${3:-42} --seats 4 --max-turns 200 --workers 10 $flags --report /tmp/report.md 2>/dev/null" ;;
log)
  decks=$(echo "$2" | sed 's#[^,]*#/tmp/pod/&.txt#g')
  docker exec hexdek-dev bash -c "cd /work && pod-sim --decks $decks --games 1 --seed ${3:-42} --seats 4 --max-turns 200 $flags --log-game /src/data/pod-results/game.log --report /tmp/report.md >/dev/null 2>&1"
  echo "data/pod-results/game.log" ;;
*) sed -n 2,6p "$0" ;;
esac
