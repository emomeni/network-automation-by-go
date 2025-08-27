package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Router struct {
	DeviceType string `json:"device_type"`
	IP         string `json:"ip"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	Port       string `json:"port"`   // optional, default "22"
	Enable     string `json:"enable"` // optional: enable secret
}

type Result struct {
	IP        string   `json:"ip"`
	UpPorts   []string `json:"up_ports"`
	RawOutput string   `json:"raw_output"`
	Error     string   `json:"error,omitempty"`
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	user := os.Getenv("NET_USER")
	pass := os.Getenv("NET_PASS")
	enable := os.Getenv("NET_ENABLE")
	timeout := getTimeoutEnv("NET_TIMEOUT", 30*time.Second)
	outputFile := os.Getenv("NET_OUTPUT_FILE")
	concurrency := getIntEnv("NET_CONCURRENCY", 5)

	routers := getRoutersFromEnvOrDefault(user, pass, enable)
	results := make([]Result, len(routers))

	var wg sync.WaitGroup
	sem := make(chan struct{}, concurrency) // limit concurrent SSH sessions

	for i, r := range routers {
		wg.Add(1)
		r := r
		idx := i
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			log.Printf("--- Connecting to %s ---", r.IP)
			res := Result{IP: r.IP}
			rawOut, upPorts, err := runShowIPIntBrief(r, timeout)
			res.RawOutput = rawOut
			res.UpPorts = upPorts
			if err != nil {
				res.Error = err.Error()
				log.Printf("Error on %s: %v", r.IP, err)
			}
			results[idx] = res
		}()
	}
	wg.Wait()

	writeResults(results, outputFile)
}

// ---------- Config helpers ----------

func getRoutersFromEnvOrDefault(user, pass, enable string) []Router {
	jsonFile := os.Getenv("NET_ROUTERS_FILE")
	if jsonFile != "" {
		file, err := os.Open(jsonFile)
		if err != nil {
			log.Printf("Failed to open router config file: %v", err)
			return defaultRouters(user, pass, enable)
		}
		defer file.Close()
		var routers []Router
		if err := json.NewDecoder(file).Decode(&routers); err != nil {
			log.Printf("Failed to decode router config file: %v", err)
			return defaultRouters(user, pass, enable)
		}
		return routers
	}
	return defaultRouters(user, pass, enable)
}

func defaultRouters(user, pass, enable string) []Router {
	return []Router{
		{DeviceType: "cisco_ios", IP: "192.168.1.1", Username: firstNonEmpty(user, "admin"), Password: firstNonEmpty(pass, "cisco"), Enable: enable},
		{DeviceType: "cisco_ios", IP: "192.168.1.2", Username: firstNonEmpty(user, "admin"), Password: firstNonEmpty(pass, "cisco"), Enable: enable},
	}
}

func getTimeoutEnv(env string, fallback time.Duration) time.Duration {
	val := os.Getenv(env)
	if val == "" {
		return fallback
	}
	t, err := time.ParseDuration(val)
	if err != nil {
		return fallback
	}
	return t
}

func getIntEnv(env string, fallback int) int {
	val := strings.TrimSpace(os.Getenv(env))
	if val == "" {
		return fallback
	}
	n, err := strconv.Atoi(val)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// ---------- Output ----------

func writeResults(results []Result, outputFile string) {
	// If a JSON file is requested, write structured output there and print brief console summary.
	if outputFile != "" && strings.HasSuffix(strings.ToLower(outputFile), ".json") {
		f, err := os.Create(outputFile)
		if err != nil {
			log.Printf("Failed to open output file: %v", err)
		} else {
			defer f.Close()
			enc := json.NewEncoder(f)
			enc.SetIndent("", "  ")
			if err := enc.Encode(results); err != nil {
				log.Printf("Failed to write JSON: %v", err)
			}
		}
		for _, r := range results {
			if r.Error != "" {
				fmt.Printf("❌ %s error: %s\n", r.IP, r.Error)
			} else {
				fmt.Printf("✅ %s UP: %v\n", r.IP, r.UpPorts)
			}
		}
		return
	}

	// Else: write human-friendly to stdout (and to file if provided but not .json).
	var out io.Writer = os.Stdout
	if outputFile != "" {
		f, err := os.Create(outputFile)
		if err != nil {
			log.Printf("Failed to open output file: %v", err)
		} else {
			defer f.Close()
			out = io.MultiWriter(os.Stdout, f)
		}
	}
	for _, r := range results {
		fmt.Fprintf(out, "\n========== %s ==========\n%s\n", r.IP, r.RawOutput)
		if r.Error != "" {
			fmt.Fprintf(out, "❌ Error on %s: %s\n", r.IP, r.Error)
		} else if len(r.UpPorts) > 0 {
			fmt.Fprintf(out, "✅ Interfaces UP on %s: %s\n", r.IP, strings.Join(r.UpPorts, ", "))
		} else {
			fmt.Fprintf(out, "⚠️  No interfaces are up on %s\n", r.IP)
		}
	}
}

// ---------- SSH + Command ----------

func runShowIPIntBrief(r Router, timeout time.Duration) (string, []string, error) {
	port := r.Port
	if port == "" {
		port = "22"
	}

	hkcb, err := hostKeyCallbackFromEnv()
	if err != nil {
		return "", nil, fmt.Errorf("host key setup: %w", err)
	}

	authMethods, err := getAuthMethods(r)
	if err != nil {
		return "", nil, err
	}

	cfg := &ssh.ClientConfig{
		User:            r.Username,
		Auth:            authMethods,
		HostKeyCallback: hkcb,
		Timeout:         timeout, // dial/handshake
	}

	addr := r.IP + ":" + port
	client, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return "", nil, fmt.Errorf("dial %s: %w", addr, err)
	}
	defer client.Close()

	sess, err := client.NewSession()
	if err != nil {
		return "", nil, fmt.Errorf("new session: %w", err)
	}
	defer sess.Close()

	if err := sess.RequestPty("vt100", 80, 40, ssh.TerminalModes{}); err != nil {
		return "", nil, fmt.Errorf("request pty: %w", err)
	}

	stdin, err := sess.StdinPipe()
	if err != nil {
		return "", nil, fmt.Errorf("stdin pipe: %w", err)
	}
	var outBuf bytes.Buffer
	sess.Stdout = &outBuf
	sess.Stderr = &outBuf

	if err := sess.Shell(); err != nil {
		return "", nil, fmt.Errorf("start shell: %w", err)
	}

	// Build commands
	commands := []string{"terminal length 0"}
	if shouldEnable(r.Enable) {
		if strings.TrimSpace(r.Enable) != "" {
			commands = append(commands, "enable", r.Enable)
		} else {
			commands = append(commands, "enable")
		}
	}
	commands = append(commands, "show ip interface brief", "exit")

	for _, c := range commands {
		if _, err := fmt.Fprintf(stdin, "%s\n", c); err != nil {
			return "", nil, fmt.Errorf("send cmd %q: %w", c, err)
		}
	}

	// Wait with a runtime guard (covers shell/command execution)
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()

	select {
	case err := <-done:
		if err != nil && !strings.Contains(err.Error(), "EOF") {
			return "", nil, fmt.Errorf("shell wait: %w", err)
		}
	case <-time.After(timeout):
		return "", nil, fmt.Errorf("command timeout after %s", timeout)
	}

	all := outBuf.String()
	cmdOut := sliceCommandOutput(all, "show ip interface brief")
	upPorts := ParseShowIPInterfaceBrief(cmdOut)

	return cmdOut, upPorts, nil
}

// Choose to enter enable mode based on env:
func shouldEnable(enableSecret string) bool {
	mode := strings.ToLower(os.Getenv("NET_ENABLE_MODE")) // auto|skip|force
	switch mode {
	case "skip":
		return false
	case "force":
		return true
	default: // auto
		return strings.TrimSpace(enableSecret) != ""
	}
}

// Support for SSH key authentication, password, or both.
// Uses NET_SSH_KEY for private key path if set.
func getAuthMethods(r Router) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	keyPath := os.Getenv("NET_SSH_KEY")
	if keyPath != "" {
		key, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("read ssh key: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("parse ssh key: %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if r.Password != "" {
		methods = append(methods, ssh.Password(r.Password))
	}
	if len(methods) == 0 {
		return nil, fmt.Errorf("no authentication method provided")
	}
	return methods, nil
}

// ---------- Output slicing & parsing ----------

func sliceCommandOutput(all, cmd string) string {
	lines := strings.Split(all, "\n")
	start := -1
	for i, l := range lines {
		if strings.Contains(l, cmd) {
			start = i + 1 // after echoed cmd
			break
		}
	}
	if start == -1 {
		return all
	}
	for j := start; j < len(lines); j++ {
		lj := strings.TrimSpace(lines[j])
		if len(lj) > 0 {
			last := lj[len(lj)-1]
			if last == '#' || last == '>' {
				return strings.Join(lines[start:j], "\n")
			}
		}
	}
	return strings.Join(lines[start:], "\n")
}

// Exported for testability
func ParseShowIPInterfaceBrief(output string) []string {
	var up []string
	sc := bufio.NewScanner(strings.NewReader(output))

	// Increase buffer to handle very large tables
	buf := make([]byte, 0, 256*1024)
	sc.Buffer(buf, 10*1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		low := strings.ToLower(line)
		// Skip headers/separators/prompts
		if strings.HasPrefix(low, "interface") || strings.Contains(low, "ip-address") ||
			strings.HasPrefix(low, "---") || strings.HasSuffix(low, "#") || strings.HasSuffix(low, ">") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		// Last field is protocol; status may be multi-word ("administratively down")
		protocol := fields[len(fields)-1]
		status := strings.Join(fields[4:len(fields)-1], " ")
		if strings.EqualFold(status, "up") && strings.EqualFold(protocol, "up") {
			iface := fields[0]
			up = append(up, iface)
		}
	}
	return up
}

// ---------- Host key policy ----------

func hostKeyCallbackFromEnv() (ssh.HostKeyCallback, error) {
	strict := os.Getenv("NET_STRICT_HOSTKEY") == "1"
	path := os.Getenv("NET_KNOWN_HOSTS")
	if strict {
		if path == "" {
			return nil, fmt.Errorf("NET_STRICT_HOSTKEY=1 but NET_KNOWN_HOSTS is empty")
		}
		cb, err := knownhosts.New(path)
		if err != nil {
			return nil, fmt.Errorf("known_hosts load (%s): %w", path, err)
		}
		// Wrap to augment error with hostname/addr
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			if err := cb(hostname, remote, key); err != nil {
				return fmt.Errorf("host key mismatch for %s (%s): %w", hostname, remote, err)
			}
			return nil
		}, nil
	}
	return ssh.InsecureIgnoreHostKey(), nil
}

// ---------- misc ----------

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}