until grep -q "== l480-" results/run.log || grep -q "ALL DONE" results/run.log; do sleep 10; done
pkill -f "bash run.sh"; pkill -f llama-bench; pkill -f llama-server
echo "$(date +%H:%M:%S) stopped before the l480 profile (the user chose t470sim only)" >> results/run.log
