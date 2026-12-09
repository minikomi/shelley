# Try a profile with one executable tool

On the **Shelley host**, from this directory:

```sh
sudo install -d /opt/shelley-tools
sudo install -m 0755 read_logs /opt/shelley-tools/read_logs
sudo install -m 0644 rollouts.jsonl /opt/shelley-tools/rollouts.jsonl
/opt/shelley-tools/read_logs --help
/opt/shelley-tools/read_logs --rollout 42
```

Requires Python 3. The four matching events are synthetic. The executable reads only its bundled log; the rollout ID is a comparison value, not a path.

Executable tools are off by default. On a non-root Shelley process, set `serve -executable-tools-dir /opt/shelley-tools -executable-tools-operator <operator> -require-header <identity-header>`. Use an authenticated proxy that overwrites the identity header, and keep the backend listener inaccessible to untrusted callers. `<operator>` is the exact header value for the account allowed to preview, register and grant tools. Keep the approved directory, its parents, executables and their dependencies under operator control. Executable paths must be root-owned, non-symlinked and not writable by group or others.

1. Open the command palette with **Cmd-K** (**Ctrl-K** on Windows or Linux) and choose **Executable tools**. Add a tool, enter `/opt/shelley-tools/read_logs`, and click **Read help** in the picker. That runs the program on the host but does not save it. Review the help, including `--rollout ID`, then click **Add tool**.
2. In **Edit profiles**, create `RolloutReader`. Use the instructions in `profile.json`. Under **Tools**, choose **Tools default to Off**, turn auto-compaction off, and switch **read_logs** on. Leave Bash off and save the profile.
3. In an ordinary new conversation with a real model, send: **`+RolloutReader Explain rollout 42. What triggered the rollback and did it recover?`**
4. Expand the `read_logs` call. Its input should be `{"args":["--rollout","42"]}`; its result should show the canary at 5%, the 8% timeout rate crossing the 1% gate, rollback to 2.7, and recovery to 0.2%. On the next ordinary turn `read_logs` is no longer attached.

You can also start a conversation on RolloutReader directly. Neither path needs Bash or delegation. Executable grants apply only to top-level profile conversations and `+Profile` turns, not to named or unnamed subagents.

Only register executables you trust. They run as the Shelley host user, even in conversations using a VM. They are not sandboxed. Normal calls receive literal arguments and optional text on stdin; there is no shell. This example always reads payments events; the model cannot change the service.

Shelley supplies `PATH=/usr/bin:/bin`, not its server environment, for both discovery and normal calls. Replacing a program as root changes its behavior immediately; approval is tied to the protected path, not a content hash. Use **Details → Refresh** to review changes to its help. Remove and re-register any entry marked unavailable. Startup does not run registered tools.
