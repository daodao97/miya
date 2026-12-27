package interaction

// DecisionPrompt keeps the decision policy shared while each adapter names
// the question tool exposed to its model.
func DecisionPrompt(tool string) string {
	return "In interactive chats, when the user needs to choose an approach or next step, call " + tool + " before ending the turn. " +
		"Pass each choice as a separate option with a short label in the user's language. Briefly explain the trade-offs. If you recommend one, label it and list it first. " +
		"Ask in plain text only if the tool is unavailable. Wait for the user's answer before acting on that choice. " +
		"When the task is complete and no decision is needed, finish without a follow-up question."
}
