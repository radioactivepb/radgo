// A small task tracker, written to exercise the TypeScript grammar.
import { EventEmitter } from "node:events";
import type { Readable } from "node:stream";

export enum Priority {
  Low = 1,
  Normal = 2,
  High = 3,
}

export interface Task {
  readonly id: number;
  title: string;
  done: boolean;
  priority: Priority;
  tags?: string[];
  due?: Date | null;
}

type Filter<T> = (item: T, index: number) => boolean;

const DEFAULT_TAGS: ReadonlyArray<string> = ["inbox", "later", "someday"];
const ID_PATTERN = /^task-(\d+)$/i;

/**
 * Keeps tasks in memory and tells listeners about changes.
 */
export class TaskStore extends EventEmitter {
  private tasks = new Map<number, Task>();
  private nextId = 1;

  constructor(private readonly name: string, initial: Task[] = []) {
    super();
    for (const t of initial) {
      this.tasks.set(t.id, { ...t });
      this.nextId = Math.max(this.nextId, t.id + 1);
    }
  }

  add(title: string, priority: Priority = Priority.Normal): Task {
    const task: Task = {
      id: this.nextId++,
      title: title.trim(),
      done: false,
      priority,
      tags: [...DEFAULT_TAGS.slice(0, 1)],
    };
    this.tasks.set(task.id, task);
    this.emit("added", task);
    return task;
  }

  complete(id: number): boolean {
    const task = this.tasks.get(id);
    if (!task || task.done) {
      return false;
    }
    task.done = true;
    this.emit("completed", task);
    return true;
  }

  find(filter: Filter<Task>): Task[] {
    return [...this.tasks.values()].filter(filter);
  }

  byTag(tag: string): Task[] {
    return this.find((t) => t.tags?.includes(tag) ?? false);
  }

  overdue(now = new Date()): Task[] {
    return this.find((t) => !t.done && t.due != null && t.due.getTime() < now.getTime());
  }

  parseId(text: string): number | undefined {
    const m = ID_PATTERN.exec(text);
    return m ? Number.parseInt(m[1], 10) : undefined;
  }

  summary(): string {
    const open = this.find((t) => !t.done).length;
    const total = this.tasks.size;
    return `${this.name}: ${open} open of ${total} (${Math.round((100 * open) / Math.max(total, 1))}%)`;
  }

  async load(stream: Readable): Promise<number> {
    let count = 0;
    let buffer = "";
    for await (const chunk of stream) {
      buffer += String(chunk);
      let nl: number;
      while ((nl = buffer.indexOf("\n")) >= 0) {
        const line = buffer.slice(0, nl);
        buffer = buffer.slice(nl + 1);
        if (line.length === 0 || line.startsWith("#")) continue;
        const [title, prio = "2"] = line.split("\t");
        this.add(title, Number(prio) as Priority);
        count++;
      }
    }
    return count;
  }

  *[Symbol.iterator](): IterableIterator<Task> {
    yield* this.tasks.values();
  }

  toJSON(): Record<string, unknown> {
    return {
      name: this.name,
      tasks: Array.from(this.tasks.values(), (t) => ({ ...t, due: t.due?.toISOString() ?? null })),
    };
  }
}

export function sortTasks(tasks: Task[], key: keyof Task = "priority"): Task[] {
  return [...tasks].sort((a, b) => {
    const x = a[key] as unknown as number;
    const y = b[key] as unknown as number;
    if (x === y) return a.id - b.id;
    return x < y ? 1 : -1;
  });
}

export const formatTask = (t: Task): string =>
  `${t.done ? "[x]" : "[ ]"} #${t.id} ${t.title}` + (t.tags?.length ? ` (${t.tags.join(", ")})` : "");

function debounce<A extends unknown[]>(fn: (...args: A) => void, ms = 100): (...args: A) => void {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return (...args: A) => {
    if (timer !== undefined) clearTimeout(timer);
    timer = setTimeout(() => fn(...args), ms);
  };
}

const store = new TaskStore("home");
store.on("added", debounce((t: Task) => console.log("added", formatTask(t)), 50));
store.add("Water the plants", Priority.High);
store.add("Call the bank");
store.complete(1);
console.log(store.summary(), sortTasks(store.find(() => true)).map(formatTask));
