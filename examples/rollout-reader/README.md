# Try a profile with one executable tool

On the **Shelley host**, from this directory:

```sh
sudo install -d /opt/shelley-tools
sudo install -m 0755 read-logs /opt/shelley-tools/read-logs
sudo install -m 0644 rollouts.jsonl /opt/shelley-tools/rollouts.jsonl
printf '%s\n' '{"rollout_id":"42"}' | /opt/shelley-tools/read-logs --service payments
```

Requires Python 3. The four matching events are synthetic. The executable reads only its bundled log; the rollout ID is a comparison value, not a path.

1. In **Edit profiles**, create `RolloutReader`. Use the instructions in `profile.json`. Under **Tools**, choose **Tools default to Off**, leave Bash off, and turn auto-compaction off.
2. Choose **Attach executable**. Copy `name`, `description`, `input_schema`, `path`, and the fixed argument array from `profile.json`. Save the profile. No **Use when** sentence is needed for `+RolloutReader`.
3. In an ordinary new conversation with a real model, send: **`+RolloutReader Explain rollout 42. What triggered the rollback and did it recover?`**
4. Expand the `read_logs` call. Its input should be `{"rollout_id":"42"}`; its result should show the canary at 5%, the 8% timeout rate crossing the 1% gate, rollback to 2.7, and recovery to 0.2%. On the next ordinary turn `read_logs` is no longer attached.

Only attach executables you trust. They run as the Shelley host user, not in a sandbox. Fixed arguments are set by the profile author; the model supplies JSON on stdin.
