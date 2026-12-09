package notifier

// WeChatWorkTextByteLimit is retained for legacy text-splitting callers in Agent/Slack flows.
const WeChatWorkTextByteLimit = 2048

// WeChatWorkTextMessage is retained as an internal message DTO shared by notification/Agent callers.
type WeChatWorkTextMessage struct {
	ToUser  string
	ToParty string
	ToTag   string
	Content string
}

// WeChatWorkTemplateCardMessage is retained as an internal structured card DTO for Agent callers.
type WeChatWorkTemplateCardMessage struct {
	ToUser       string
	ToParty      string
	ToTag        string
	Title        string
	Description  string
	URL          string
	FallbackText string
	Buttons      []WeChatWorkTemplateCardButton
}

// WeChatWorkTemplateCardButton represents an action button on an internal card DTO.
type WeChatWorkTemplateCardButton struct {
	Key   string
	Text  string
	URL   string
	Style string
}

// WeChatWorkSendResult represents an outbound delivery result returned by notification senders.
type WeChatWorkSendResult struct {
	ErrCode        int
	ErrMsg         string
	InvalidUser    string
	InvalidParty   string
	InvalidTag     string
	UnlicensedUser string
	MessageID      string
	ResponseBody   string
}

func truncateUTF8Bytes(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	output := make([]rune, 0, len(value))
	total := 0
	for _, r := range value {
		size := len(string(r))
		if total+size > limit {
			break
		}
		output = append(output, r)
		total += size
	}
	return string(output)
}
