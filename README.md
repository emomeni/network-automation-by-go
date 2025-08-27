# Cisco Router SSH Interface Status Tool

This tool connects to one or more Cisco IOS routers via SSH, runs `show ip interface brief`, and reports which interfaces are up. It supports concurrency, flexible configuration via environment variables and JSON files, and outputs results in either human-readable or JSON format.

---

## Features

- **Concurrent SSH connections** (default: 5, configurable)
- **Supports password and SSH key authentication**
- **Configurable router list via environment variables or JSON file**
- **Strict or non-strict host key verification**
- **Configurable SSH connection timeout**
- **Output results to stdout and/or file (plain text or JSON)**
- **Robust parsing of Cisco IOS command output**
- **Optional enable mode for routers requiring it**

---

## Usage

### 1. Environment Variables

| Variable             | Purpose                                            | Example                         |
|----------------------|----------------------------------------------------|----------------------------------|
| `NET_USER`           | SSH username (default: `admin`)                    | `export NET_USER=admin`          |
| `NET_PASS`           | SSH password (default: `cisco`)                    | `export NET_PASS=password123`    |
| `NET_ENABLE`         | Enable secret (if required by device)              | `export NET_ENABLE=enablepass`   |
| `NET_SSH_KEY`        | Path to SSH private key (optional)                 | `export NET_SSH_KEY=~/.ssh/id_rsa` |
| `NET_KNOWN_HOSTS`    | Path to known_hosts file (for strict mode)         | `export NET_KNOWN_HOSTS=~/.ssh/known_hosts` |
| `NET_STRICT_HOSTKEY` | Set to `1` for strict host key checking            | `export NET_STRICT_HOSTKEY=1`    |
| `NET_TIMEOUT`        | SSH timeout duration (default: `30s`)              | `export NET_TIMEOUT=45s`         |
| `NET_OUTPUT_FILE`    | Path to output file (plain text or `.json`)        | `export NET_OUTPUT_FILE=result.json` |
| `NET_CONCURRENCY`    | Number of concurrent SSH sessions (default: `5`)   | `export NET_CONCURRENCY=10`      |
| `NET_ROUTERS_FILE`   | Path to JSON file with router list                 | `export NET_ROUTERS_FILE=routers.json` |
| `NET_ENABLE_MODE`    | Control enable command: `auto|skip|force`          | `export NET_ENABLE_MODE=auto`    |

### 2. Router List Configuration

You can specify routers via a JSON file (`NET_ROUTERS_FILE`):

```json
[
  {
    "device_type": "cisco_ios",
    "ip": "192.168.1.1",
    "username": "admin",
    "password": "cisco",
    "port": "22",
    "enable": "enablepass"
  },
  {
    "device_type": "cisco_ios",
    "ip": "192.168.1.2",
    "username": "admin",
    "password": "cisco",
    "port": "22"
  }
]
```

If no file is provided, the tool uses two sample routers with defaults.

---

## How It Works

1. **Reads configuration** from environment variables and/or JSON file.
2. **Spawns concurrent goroutines** (workers) to connect to routers via SSH.
3. **Sends commands** to each router:
    - `terminal length 0` (no paging)
    - Optionally `enable` + secret (if required)
    - `show ip interface brief`
    - `exit`
4. **Parses the output** to find interfaces that are "up/up".
5. **Logs errors**, prints results to console, and optionally saves results to a file.

---

## Output

- **Human-readable:** Prints per-router output and summaries to stdout.
- **JSON:** If output file ends with `.json`, writes structured result for each router.

### Example Output (human-readable):

```
========== 192.168.1.1 ==========
Interface  IP-Address  OK?  Method  Status  Protocol
...
✅ Interfaces UP on 192.168.1.1: GigabitEthernet0/1, GigabitEthernet0/2

========== 192.168.1.2 ==========
...
⚠️  No interfaces are up on 192.168.1.2
```

### Example Output (JSON):

```json
[
  {
    "ip": "192.168.1.1",
    "up_ports": ["GigabitEthernet0/1", "GigabitEthernet0/2"],
    "raw_output": "...",
    "error": ""
  },
  {
    "ip": "192.168.1.2",
    "up_ports": [],
    "raw_output": "...",
    "error": "dial tcp ..."
  }
]
```

---

## Security Notes

- Use SSH key authentication for better security.
- Use strict host key checking (`NET_STRICT_HOSTKEY=1`) in production.
- Do **not** hardcode passwords or secrets in code or config files.

---

## Requirements

- Go 1.18+ recommended.
- Cisco IOS routers reachable via SSH.
- SSH credentials (username/password or private key).

---

## Running

```sh
go run router_ssh_connect.go
```

Or build and run:

```sh
go build -o router-ssh-tool router_ssh_connect.go
./router-ssh-tool
```

---

## License

MIT

---

## Troubleshooting

- **Connection errors:** Check credentials, network reachability, and SSH configuration.
- **Host key errors:** Use correct `NET_KNOWN_HOSTS` path or disable strict checking for testing.
- **Parsing issues:** The parser expects standard Cisco IOS output for `show ip interface brief`.

---

## Contributing

Pull requests welcome! Please add unit tests for new features or parsers.
