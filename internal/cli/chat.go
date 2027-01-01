package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/Abdullahzg/swarmtamer/internal/brand"
	"github.com/Abdullahzg/swarmtamer/internal/config"
	"github.com/Abdullahzg/swarmtamer/internal/ipc"
)

func init() {
	register(command{name: "chat", short: "turn the governor off or on for the chat this is run in: chat off | chat on", run: cmdChat})
}

// chatWait is how long `chat` waits for the governor to have seen the agent
// the command runs in. A governor that has only just started has not looked
// at the process table yet.
var chatWait = 4 * time.Second

// cmdChat turns the governor off or on for one chat: the agent this command
// runs in. It is what an agent runs when its user answers "no" to "use
// swarmtamer for this?" (setup --every-chat). Every other chat is governed as
// before, and the chat is still shown in the views.
func cmdChat(e *Env, args []string) int {
	fs := newFlags(e, "chat")
	if fs.Parse(args) != nil {
		return 2
	}
	set := fs.Arg(0)
	switch set {
	case "off", "on":
	case "", "status":
		set = ""
	default:
		fmt.Fprintf(e.Stderr, "%s: chat takes off or on, not %q\n", brand.Name, set)
		return 2
	}
	if config.Disabled() {
		fmt.Fprintf(e.Stdout, "%s is turned off here (%s is set), so nothing is being governed.\n", brand.Name, brand.Env("DISABLE"))
		return 0
	}
	c, err := ipc.Ensure(config.Locate(), 3*time.Second)
	if err != nil {
		fmt.Fprintf(e.Stdout, "The governor is not running and did not start, so nothing is being governed.\n")
		return 1
	}
	req := ipc.ChatReq{Caller: ipc.Caller{PID: uint32(os.Getpid()), Ancestors: ipc.Ancestors(12)}, Set: set}
	var resp ipc.ChatResp
	for deadline := time.Now().Add(chatWait); ; time.Sleep(300 * time.Millisecond) {
		if err := c.Post("/v1/chat", req, &resp, 2*time.Second); err != nil {
			fmt.Fprintf(e.Stderr, "%s: %v\n", brand.Name, err)
			return 1
		}
		if resp.Found || time.Now().After(deadline) {
			break
		}
	}
	if !resp.Found {
		fmt.Fprintf(e.Stdout, "No agent was found around this command, so there is no chat to switch.\n"+
			"Have the agent run `%s chat %s` itself, inside the chat it is for.\n", brand.Name, orOff(set))
		return 1
	}
	who := fmt.Sprintf("agent #%d, %s", resp.Agent, resp.Name)
	if resp.Off {
		fmt.Fprintf(e.Stdout, "%s is off for this chat (%s): nothing it runs is queued, slowed or paused.\n"+
			"Every other chat is governed as before. Turn it back on with: %s chat on\n", brand.Name, who, brand.Name)
	} else {
		fmt.Fprintf(e.Stdout, "%s is on for this chat (%s): its heavy commands take turns with everyone else's.\n"+
			"Turn it off for this chat with: %s chat off\n", brand.Name, who, brand.Name)
	}
	return 0
}

func orOff(set string) string {
	if set == "" {
		return "off"
	}
	return set
}
