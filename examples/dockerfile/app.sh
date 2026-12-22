# Stands in for a real app: reads a variable and stops cleanly on SIGTERM.
trap 'echo "stopped cleanly"; exit 0' TERM
echo "API_KEY has ${#API_KEY} characters"
sleep infinity &
wait
