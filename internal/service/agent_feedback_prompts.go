package service

func agentWeChatFeedbackText(request agentFeedbackRequest) string {
	return finalizeAgentWeChatFeedbackText(renderAgentWeChatFeedbackTemplate(request.templateKey(), request.templateData()))
}
