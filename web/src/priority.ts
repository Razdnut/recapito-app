export type MappedPriority = "min" | "low" | "default" | "high" | "urgent";

export interface PriorityLabel {
  level: MappedPriority;
  numeric: 1 | 2 | 3 | 4 | 5;
  label: string;
}

export const PRIORITY_LEVELS: Record<MappedPriority, PriorityLabel> = {
  min: { level: "min", numeric: 1, label: "Min" },
  low: { level: "low", numeric: 2, label: "Low" },
  default: { level: "default", numeric: 3, label: "Default" },
  high: { level: "high", numeric: 4, label: "High" },
  urgent: { level: "urgent", numeric: 5, label: "Urgent" },
};

export function priorityLabel(level: MappedPriority): string {
  return PRIORITY_LEVELS[level].label;
}
