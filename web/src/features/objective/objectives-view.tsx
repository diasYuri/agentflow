import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { api } from "@/lib/api";
import { useStore } from "@/lib/store";
import { formatDate, formatTime } from "@/lib/utils";
import type { Objective } from "@/types";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, ClipboardList, Play, Plus } from "lucide-react";
import { useState } from "react";

export function ObjectivesView() {
	const selectedWorkspace = useStore((state) => state.selectedWorkspace);
	const queryClient = useQueryClient();
	const [intent, setIntent] = useState("");
	const { data: objectives = [], error } = useQuery({
		queryKey: ["objectives", selectedWorkspace],
		queryFn: () => api.objectives.list(),
		refetchInterval: 5_000,
	});
	const refresh = () =>
		queryClient.invalidateQueries({ queryKey: ["objectives"] });
	const create = useMutation({
		mutationFn: () => api.objectives.create(intent),
		onSuccess: () => {
			setIntent("");
			refresh();
		},
	});
	const action = useMutation({
		mutationFn: ({ id, action }: { id: string; action: "approve" | "plan" }) =>
			api.objectives.action(id, action),
		onSuccess: refresh,
	});
	return (
		<div className="mx-auto flex h-full w-full max-w-5xl flex-col gap-5 overflow-auto px-6 pb-6 pt-20">
			<header className="flex items-center gap-3">
				<div className="flex size-10 items-center justify-center rounded-2xl border border-border bg-background/70">
					<ClipboardList className="size-5" />
				</div>
				<div>
					<h1 className="text-xl font-medium tracking-tight">Objectives</h1>
					<p className="text-sm text-muted-foreground">{selectedWorkspace}</p>
				</div>
			</header>
			<form
				className="flex gap-2"
				onSubmit={(event) => {
					event.preventDefault();
					if (intent.trim()) create.mutate();
				}}
			>
				<Input
					value={intent}
					onChange={(event) => setIntent(event.target.value)}
					placeholder="Describe an engineering objective"
				/>
				<Button disabled={!intent.trim() || create.isPending}>
					<Plus className="mr-1 size-4" />
					Create
				</Button>
			</form>
			{error && <p className="text-sm text-destructive">{String(error)}</p>}
			<div className="space-y-3">
				{objectives.map((objective) => (
					<ObjectiveRow
						key={objective.id}
						value={objective}
						onAction={action.mutate}
						busy={action.isPending}
					/>
				))}
				{objectives.length === 0 && (
					<p className="rounded-xl border border-dashed p-6 text-sm text-muted-foreground">
						No objectives in this scope.
					</p>
				)}
			</div>
		</div>
	);
}

function ObjectiveRow({
	value,
	onAction,
	busy,
}: {
	value: Objective;
	onAction: (input: { id: string; action: "approve" | "plan" }) => void;
	busy: boolean;
}) {
	return (
		<section className="rounded-2xl border border-border bg-card p-4">
			<div className="flex gap-3">
				<div className="min-w-0 flex-1">
					<p className="font-medium">{value.intent}</p>
					<p className="mt-1 font-mono text-xs text-muted-foreground">
						{value.id} · {formatDate(value.created_at)}{" "}
						{formatTime(value.created_at)}
					</p>
				</div>
				<Badge variant="secondary">{value.status}</Badge>
			</div>
			<div className="mt-3 flex gap-2">
				{value.status === "pending_approval" && (
					<Button
						size="sm"
						disabled={busy}
						onClick={() => onAction({ id: value.id, action: "approve" })}
					>
						<Check className="mr-1 size-3.5" />
						Approve
					</Button>
				)}
				{value.status === "approved" && (
					<Button
						size="sm"
						disabled={busy}
						onClick={() => onAction({ id: value.id, action: "plan" })}
					>
						<Play className="mr-1 size-3.5" />
						Plan
					</Button>
				)}
			</div>
		</section>
	);
}
