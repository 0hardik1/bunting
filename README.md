<p align="center">
  <img src="build/appicon.png" width="112" alt="Bunting icon: a yellow and blue signal flag">
</p>

<h1 align="center">Bunting</h1>

<p align="center">A small, fast, read-only Kubernetes explorer for macOS.</p>

<p align="center">
  <img src="docs/screenshots/home.png" alt="The Bunting start screen. It lists six contexts. Each context has a signal flag, tags, and the version and latency of its API server.">
</p>

---

I made Bunting for myself. I work with many clusters, and I wanted a quick way to switch between them, look around, and read logs and events without a heavy app. It does what I need, so I am sharing it. Feel free to use it, change it, and share it.

Bunting shows its interface in the WebKit web view of macOS (through [Wails](https://wails.io)). It does not include a browser engine, so it starts fast and uses little memory.

Bunting is **read-only**. It lists, watches and reads objects and logs. It does not create, change or delete anything in your clusters, and it does not write to your kubeconfig files. This is also true for the optional AI.

## Install

1. Download the latest `Bunting-<version>.dmg` from [Releases](https://github.com/0hardik1/bunting/releases/latest).
2. Open the DMG and drag **Bunting** to **Applications**.
3. Open Bunting from Applications.

The app works on macOS 13 or later, on Apple silicon and Intel Macs.

### First start

Bunting is not notarized by Apple (notarization needs a paid developer account). Thus macOS blocks it the first time. To allow it, do one of these:

- Open Bunting once and close the warning. Then go to **System Settings > Privacy & Security**, find the message about Bunting, and click **Open Anyway**.
- Or run this command in Terminal:

  ```sh
  xattr -dr com.apple.quarantine /Applications/Bunting.app
  ```

You do this only one time. Updates that you download later need the same step.

### Requirements

- A kubeconfig file. Bunting uses `KUBECONFIG` from your login shell, or `~/.kube/config`. You can add more files in Settings.
- For EKS, GKE or AKS: the exec plugin of the cluster (`aws`, `gke-gcloud-auth-plugin`, `kubelogin`) must be on the `PATH` of your login shell. Bunting reads the environment of your login shell at startup, because apps that you open from the Dock do not get it.

## What it does

### Contexts

- The start screen shows all contexts from your kubeconfig files. There is no login.
- Bunting checks each cluster with an anonymous request to `/version`. This request uses no credentials, so no exec plugin runs and no browser login opens. The list shows the version and the latency, or "Not running" or "Unreachable".
- Each context gets a signal flag, made from its name. You can change the flag, set a display name, add tags, and mark a context as production. A production context shows a red mark and a striped band at the top of the window.
- Recent contexts stay in the rail on the left, in a fixed order. Each context remembers its last page.

![The search palette over the Health page. It lists all contexts and some actions.](docs/screenshots/palette.png)

*Press `⌘K` to switch to a different context, find an object, or run an action.*

![A Deployment in a production context, in the light theme. A red and blue striped band is at the top of the window.](docs/screenshots/light.png)

*A production context has a striped band at the top of the window. Bunting has a light and a dark theme.*

### Resources

- Lists for all resource kinds, including custom resources. The columns come from the API server, so they are the same as the columns of `kubectl get`.
- Lists update live through watches. Large lists use virtual scrolling, and a long list shows its first rows while the other rows load. A list shows a maximum of 20,000 objects, and it shows a note when the cluster has more.
- Filter a list by text or by labels (`app=web`, `tier!=db`), sort by a column, and pick a namespace.
- A list starts in the order of the names. A list of all namespaces starts in the order of the namespaces, and then the names. The header shows the sort, and a new object goes to its place in the list.
- **Health** shows nodes, pods and workloads that are not ready, and the warnings of the last hour.
- **Capacity** shows the requests and limits of each node, and the live usage if metrics-server is installed.

![The Health page. It shows the ready counts of nodes, pods and workloads, two pods that need attention, and recent warning events.](docs/screenshots/health.png)

*Health shows what is not ready and why.*

![The Pods list for all namespaces, with a short explanation of what a pod is.](docs/screenshots/pods.png)

*Each list starts with a short explanation of its kind. You can turn the explanations off in Settings. A pod that crashes shows in red. A finished pod shows in gray.*

### Insights

- The Insights page of a cluster shows what needs your attention. Bunting runs checks in a loop and keeps a list of findings, the most important first. Each finding shows the objects, the evidence, and a command or YAML that you can copy. Bunting never runs it.
- There are five packs of checks. You can turn each one on or off, and set how often it runs, for all clusters or for one cluster:
  - **Ops**: crashes, containers that run out of memory, images that cannot be pulled, pending pods and volumes, failed jobs, nodes, services with no endpoints, webhooks that are down, and certificates that expire.
  - **Apps**: the logs of the apps in the namespaces that you select. Bunting shows crashes in the code, errors that come again and again, connections that fail, and requests that end with a server error. With no namespace selected, it reads no logs.
  - **Security**: privileged pods, access to the host, cluster-admin bindings, credentials in environment variables, and namespaces with no network policy.
  - **Capacity**: full nodes, containers near their memory limit, missing requests and limits, and requests that are much larger than the usage.
  - **Upgrade**: removed APIs that are still in use, version skew, the end of support, and disruption budgets that block a drain.
- Snooze a finding for some days, or accept the risk with a reason. It comes back if it gets worse.
- The rail shows the number of critical findings of each cluster that is connected. A macOS notification can tell you about new ones.
- Export the findings to Markdown, for example for a handoff.

![The Insights page. It shows seven critical findings, the state of the nodes, pods and workloads, a summary of the AI for each pack, and the list of findings. The chat on the right explains why a Deployment crashes.](docs/screenshots/insights.png)

*The Insights page of a test cluster, with the AI on. The chat reads the cluster and cannot change it.*

The checks are plain code. They work with no AI, and nothing leaves your Mac. Bunting keeps the findings in its folder in `~/Library/Application Support`, so that it can tell you what is new. This includes short samples of log lines, with the credentials hidden.

#### AI (optional, off by default)

If you have [Claude Code](https://code.claude.com), Bunting can use it to explain the findings and to answer questions. You turn this on for each cluster.

- After the checks, the AI groups the findings by their probable cause and writes the next steps. Bunting calls it only when the findings changed.
- In the chat, ask about the cluster, an object, a finding or a log line. The AI gets no shell and no `kubectl`. It gets a few tools of Bunting that only read, and only from that cluster.
- Select the model for each pack and for the chat, and add your own instructions, for example "New nodes are normal here, we use Karpenter".
- Bunting starts the `claude` command that is on your Mac, with your own sign-in. The calls count against the limits of your plan. The loop stops when a part of the limit is used (80% by default). As an alternative, Bunting can use the `ANTHROPIC_API_KEY` variable of your login shell.

**What goes to Anthropic, when you turn the AI on for a cluster:** names, status, events and the configuration of objects. Bunting hides the values of Secrets, ConfigMaps and environment variables, and it hides texts that look like credentials. This is a filter and not a guarantee: a credential in an unusual place can pass it. The AI gets logs, and the findings of the Apps pack, only if you allow this too.

### Object pages

- **Overview**: a view for each kind. Some examples:
  - Pods: container state, last termination with an explanation of the exit code, probes, mounts and security settings.
  - Deployments, StatefulSets, DaemonSets, Jobs and CronJobs: replicas, strategy, owned ReplicaSets or Jobs, and their pods.
  - Services and Ingresses: ports, rules and the pods behind them.
  - NetworkPolicies: the rules as plain sentences.
  - Namespaces: the objects of all kinds in the namespace, in one section for each kind. Each section shows a count, and you can open it, filter it, or go to the full list.
- Each overview shows the labels and the annotations of the object. A colored dot shows which field manager set a label or an annotation (from `metadata.managedFields`), and a list below gives each manager with its operation and the time of its last write. A long annotation shows its first lines, and an annotation that holds JSON can show as a tree.
  - Roles and bindings: who has a role, and what a service account can do.
- **YAML**: syntax colors, line numbers, indent guides and find. Secret values stay hidden until you click **Show values**.
- **Events**: the events of the object, live.
- **Logs** (pods, Deployments, StatefulSets, DaemonSets, ReplicaSets and Jobs): see the next section.

![The Overview tab of a pod. It shows the owner, labels, node, IP addresses, and the container with its resources, command, environment and mounts.](docs/screenshots/pod.png)

*The overview of a pod. Links go to the ReplicaSet, the node, the service account, the ConfigMap and the Secret.*

![The Overview tab of a NetworkPolicy. The rule is written as a sentence, and the selected pods are listed.](docs/screenshots/netpol.png)

*A NetworkPolicy as a sentence, with the pods that it selects.*

### Logs

- Follow the logs of one container or all containers of a pod. Show the logs of the previous container after a crash.
- Follow the logs of all pods of a workload together, in the **Logs** tab of a Deployment, StatefulSet, DaemonSet, ReplicaSet or Job. Each line shows its pod, and the lines of all pods are in the sequence of their timestamps. Select one container to follow only that container of all pods, for example the main container without the sidecars. When a rollout starts new pods, or when a container starts again, Bunting follows them automatically. If the connection of a log breaks while its container still runs (for example, when a kubelet or the API server starts again), Bunting connects again and continues after the last line. Click the pod of a line to open the logs of that pod. Bunting follows at most 50 containers at the same time.
- Bunting reads JSON logs (zap, logrus, pino, slog, ECS), logfmt, klog, zerolog and zap console output, and HTTP access logs. There are three formats: **Compact** shows each line as one short row with the level, the message and the first fields. **Expanded** opens all lines. **Raw** shows the text as the container wrote it.
- Click a line to open it. A JSON line opens as a tree: objects and arrays are collapsed, and you can open them one at a time or all together. You can copy a value or the full JSON, and filter the logs by a value. If a text value holds a correct JSON document (a request body, for example), it also shows as a tree. Click **JSON** to see the text again.
- The view keeps the last 20,000 lines. While you read older lines, no line goes away. If a container writes lines faster than Bunting can show them, a note shows how many lines are not there. A line longer than 1 MB is cut.
- Filter by text or by a regular expression (`/timeout|refused/`). Show only warnings and errors.
- Save the logs to a file.

![The Logs tab of a pod with JSON logs. Each line shows the time, the level, the message and the fields. Error lines have a red mark.](docs/screenshots/logs.png)

*JSON logs, formatted. Warnings and errors are marked, and you can show only them.*

### Keyboard shortcuts

| Keys | Action |
| --- | --- |
| `⌘K` | Search objects, kinds, contexts and actions. Type a short name first to search one kind, for example `po nginx` or `svc api`. |
| `⌘E` | Switch context |
| `⌘1` … `⌘9` | Open a recent context |
| `⌘0` | Show all contexts |
| `⌘[` / `⌘]` | Back and forward |
| `/` | Filter the list |
| `↑` `↓` `↵` | Move in a list and open |
| `⌘F` | Find in YAML |
| `⌘,` | Settings |

## Build from source

You need:

- macOS 13 or later
- Go 1.26 or later
- Node.js 22 or later
- Xcode command line tools (`xcode-select --install`)
- The Wails CLI v2

```sh
git clone https://github.com/0hardik1/bunting.git
cd bunting
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails build
open build/bin/Bunting.app
```

To work on the app with live reload, run `wails dev`. It uses the same path as `wails build` (`build/bin/Bunting.app`), so stop `wails dev` before you run `wails build`.

To make a DMG from a build:

```sh
scripts/make-dmg.sh build/bin/Bunting.app build/bin/Bunting.dmg
```

### Tests

```sh
go test ./...
npm --prefix frontend run check
```

The integration tests connect to a real cluster. They run only when you set `BUNTING_IT` to a context name:

```sh
BUNTING_IT=docker-desktop go test -run Integration -v .
```

### Pull requests

The `main` branch accepts changes only through pull requests. The [CI workflow](.github/workflows/ci.yml) runs the type check, the frontend tests, the frontend build, `gofmt`, `go vet` and the Go tests on each pull request, and a pull request can merge only when they pass. Pull requests merge with squash or rebase, so the history of `main` stays linear.

[Dependabot](.github/dependabot.yml) opens pull requests for new versions of the Go modules, the npm packages and the GitHub Actions every Monday. It waits 7 days after a release before it proposes it. Dependabot also opens pull requests for security fixes at once.

## Releases

The [Release workflow](.github/workflows/release.yml) builds a universal app (Apple silicon and Intel), packs it into a DMG, and attaches the DMG and its SHA-256 checksum to a GitHub release. To publish a new version, push a tag:

```sh
git tag v0.2.0
git push origin v0.2.0
```

To get a DMG without a release, run the workflow by hand (**Actions > Release > Run workflow**). The DMG is then a workflow artifact.

## How it works

- Bunting reads kubeconfig files with client-go. It never writes to them.
- Lists use the `Table` format of the API server, in pages of 500 objects. Watches send changes to the window in batches every 120 ms, and the window applies them at most one time for each frame.
- Log streams send lines in batches every 50 ms. The window parses them in small parts so that it stays smooth. A stream of more than one container sorts its lines by the timestamp of the kubelet: the first lines wait a short time until each container sent its last lines, and after that the lines of each batch are sorted.
- Settings are in `~/Library/Application Support/Bunting/settings.json`.

| Path | Contents |
| --- | --- |
| `main.go`, `app.go` | Window, menus, app lifecycle |
| `contexts.go` | Kubeconfig contexts, provider detection, the anonymous probe |
| `cluster.go` | Connections, API discovery, sidebar sections |
| `tables.go` | Lists, watches, YAML, secret masking |
| `logs.go` | Log streams, save to file |
| `summary.go` | Capacity summary, search index |
| `namespace.go` | The objects of all kinds in one namespace |
| `settings.go`, `env.go` | Settings file, login shell environment |
| `frontend/src/views` | Start screen, rail, sidebar, health, capacity, list and object pages |
| `frontend/src/components` | Search, context switcher, YAML view, log view, dialogs, overviews for each kind (`detail/`) |
| `frontend/src/lib` | State, API calls, live tables, log parser, YAML colors, flags |

## Not included

- Commands that change the cluster: edit, delete, scale, restart, exec into a container, port forwarding
- A topology map of namespaces and workloads
- Helm releases
- Builds for Windows and Linux

## License

[MIT](LICENSE)
