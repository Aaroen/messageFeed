package notifier

// ChannelTextByteLimit is the max byte chunk length for outbound channel messages.
const ChannelTextByteLimit = 2048

// ChannelTextMessage represents an outbound plain-text message for a notification/agent channel.
type ChannelTextMessage struct {
	ToUser  string
	ToParty string
	ToTag   string
	Content string
}

// ChannelTemplateCardMessage represents an outbound structured card message DTO.
type ChannelTemplateCardMessage struct {
	ToUser       string
	ToParty      string
	ToTag        string
	Title        string
	Description  string
	URL          string
	FallbackText string
	Buttons      []ChannelTemplateCardButton
}

// ChannelTemplateCardButton represents an action button on an outbound card DTO.
type ChannelTemplateCardButton struct {
	Key   string
	Text  string
	URL   string
	Style string
}

// ChannelSendResult represents an outbound delivery result returned by channel senders.
type ChannelSendResult struct {
	ErrCode        int
	ErrMsg         string
	InvalidUser    string
	InvalidParty   string
	InvalidTag     string
	UnlicensedUser string
	MessageID      string
	ResponseBody   string
}
