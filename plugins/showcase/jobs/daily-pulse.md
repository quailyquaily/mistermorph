Run a concise morning pulse check using the Showcase plugin environment:

1. Check `"$SHOWCASE_DATA_DIR/state.json"` (if it exists) and summarize how many hook events, user notes, and loopback channel deliveries were recorded recently.
2. If the job has an attached workspace, report its current Git branch and working-tree cleanliness (`git status -sb`).
3. Keep the entire report under 6 bullet points.
