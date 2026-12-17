package office

// The agents standing by the Issues board, the PR board and the task queue (src/server/stations.ts):
// whoever walks up types one a request, which hires it there if nobody is.

func init() {
	handle(map[string]handler{"station.prompt": stationPrompt})
}

func stationPrompt(o *Office, c *Client, msg Msg) {
	who := c.peer.Name
	f := o.here(c)
	if f == nil {
		return
	}
	deskID := str(msg["deskId"], 32)
	// Nobody there yet: whoever asks first hires it, on their own sign-ins.
	signIn := ""
	if !f.workers.DeskOccupied(deskID) {
		signIn = claudeFor(string(f.workers.OfficeDefault().Provider))
	}
	o.withSignIn(c, signIn, func() {
		info, hired, err := f.workers.Station(deskID, who, str(msg["prompt"], 20000), c.accountID)
		if err != "" {
			o.warn(c, err)
		} else if hired {
			o.toastFloor(f, who+" asked the "+info.Name+" something", "info")
		}
	}, nil)
}
