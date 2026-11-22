import { create } from "zustand";
import { useAuthStore } from "@/stores/authStore";

export type ConflictResolutionAction = "keep_local" | "accept_server" | "save_copy";

export interface ConflictItem {
  id: string;
  entityType: "note" | "mindmap";
  entityId: string;
  title?: string;
  localContent: string;
  serverContent: string;
  expectedRevision: number;
  serverRevision: number;
  serverUpdatedAt?: string;
  serverSnapshot?: Record<string, unknown>;
  onResolve: (action: ConflictResolutionAction) => Promise<void>;
}

interface ConflictStoreState {
  queue: ConflictItem[];
  isModalOpen: boolean;
  enqueueConflict: (item: Omit<ConflictItem, "id">) => void;
  dismissCurrent: () => void;
  openModal: () => void;
  closeModal: () => void;
  clearAll: () => void;
}

export const useConflictStore = create<ConflictStoreState>((set, get) => ({
  queue: [],
  isModalOpen: false,

  enqueueConflict: (item) => {
    const id = `${item.entityType}:${item.entityId}:${Date.now()}`;
    const nextQueue = [...get().queue.filter((q) => !(q.entityType === item.entityType && q.entityId === item.entityId)), { ...item, id }];
    set({ queue: nextQueue, isModalOpen: true });
    useAuthStore.getState().setSyncStatus("conflict", nextQueue.length);
  },

  dismissCurrent: () => {
    const [, ...rest] = get().queue;
    set({ queue: rest, isModalOpen: rest.length > 0 });
    useAuthStore.getState().setSyncStatus(rest.length > 0 ? "conflict" : "synced", rest.length);
  },

  openModal: () => {
    if (get().queue.length > 0) {
      set({ isModalOpen: true });
    }
  },

  closeModal: () => set({ isModalOpen: false }),

  clearAll: () => {
    set({ queue: [], isModalOpen: false });
  },
}));
