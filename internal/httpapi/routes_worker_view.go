package httpapi

// A worker as the phone sees it (/lite): its conversation as a chat (internal/convo) and the folder
// it works in (internal/workfiles). The live office answers both.

var conversationRoute = Route{Method: "GET", Paths: []string{"/api/conversation"}, Handle: func(o *Office, r *Request) {
	if o.Conversation == nil {
		Send(r.W, 404, errBody{"No such floor"})
		return
	}
	o.Conversation(r.W, r.R)
}}

var workFilesRoute = Route{Paths: []string{"/api/workfiles"}, Handle: func(o *Office, r *Request) {
	if o.WorkFiles == nil {
		Send(r.W, 404, errBody{"No such floor"})
		return
	}
	o.WorkFiles(r.W, r.R)
}}
