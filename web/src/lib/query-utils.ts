import type { QueryClient } from "@tanstack/react-query";

export function invalidateProjectSessionLists(
	queryClient: QueryClient,
	projectName?: string | null,
) {
	void projectName;
	return queryClient.invalidateQueries({ queryKey: ["sessions"] });
}

export function invalidateConversationQueries(
	queryClient: QueryClient,
	sessionId: string,
	projectName?: string | null,
) {
	const tasks = [
		queryClient.invalidateQueries({ queryKey: ["session", sessionId] }),
		queryClient.invalidateQueries({ queryKey: ["tool-calls", sessionId] }),
		queryClient.invalidateQueries({ queryKey: ["sessions"] }),
	];
	void projectName;
	return Promise.all(tasks);
}
