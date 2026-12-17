package pty

// Running is a program in a terminal of its own that the office runs itself, outside the host:
// a sign-in it runs for someone (internal/signins), which nothing needs after the office stops.
type Running struct{ p *proc }

// Run starts o in a new terminal. onData gets its output as whole UTF-8 characters; onExit its
// exit code, once, after the last onData.
func Run(o SpawnOpts, onData func(string), onExit func(code int)) (*Running, error) {
	p, err := startProc(o, onData, onExit)
	if err != nil {
		return nil, err
	}
	return &Running{p}, nil
}

// Write types data into its terminal.
func (r *Running) Write(data string) { r.p.write(data) }

// Kill hangs up on it.
func (r *Running) Kill() { r.p.kill() }
