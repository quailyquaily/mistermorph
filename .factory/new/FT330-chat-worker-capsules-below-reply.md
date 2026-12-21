---
branch: factory/FT330-chat-worker-capsules-below-reply
---
# Move chat worker capsules below the reply

## lyric · 2026-12-22 08:03
In the Console chat view, move both subagent (spawn) and coder worker capsules from the top of the assistant reply to **below the reply and above the DETAILS row**.

Keep the existing capsule appearance, worker ordering, status updates, and click-to-open worker details behavior. The reply's DETAILS entry must continue to open the reply details, independently of the worker details. Handle replies with no workers and replies with multiple workers without leaving unnecessary space or duplicating capsules. Apply the placement consistently to running and completed workers and on desktop and mobile.

Add or update relevant Console tests to verify ordering and both detail entry points, and run the applicable Console checks.
