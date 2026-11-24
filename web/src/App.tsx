import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useEffect } from "react";
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { ConflictModal } from "@/components/sync/ConflictModal";
import { Alert, Button, GlassCard, ToastHost } from "@/components/ui";
import { useT } from "@/i18n";
import { AppShell } from "@/layouts/AppShell";
import { SyncEngine } from "@/lib/syncEngine";
import { AttachmentsPage } from "@/pages/AttachmentsPage";
import { BootstrapPage } from "@/pages/BootstrapPage";
import { LoginPage } from "@/pages/LoginPage";
import { MigrationWizardPage } from "@/pages/MigrationWizardPage";
import { MindmapsPage } from "@/pages/MindmapsPage";
import { NiannianPage } from "@/pages/NiannianPage";
import { NoteDetailPage } from "@/pages/NoteDetailPage";
import { NotesPage } from "@/pages/NotesPage";
import { PublicSharePage } from "@/pages/PublicSharePage";
import { SettingsPage } from "@/pages/SettingsPage";
import { registerQueryCacheClearHook, useAuthStore } from "@/stores/authStore";
import { useConflictStore } from "@/stores/conflictStore";
import { useThemeStore } from "@/stores/themeStore";
import { subscribeSystemAppearanceChange } from "@/utils/theme";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: false,
      refetchOnWindowFocus: false,
    },
  },
});

const syncEngine = new SyncEngine(queryClient);

registerQueryCacheClearHook(() => {
  syncEngine.stop();
  useConflictStore.getState().clearAll();
  void queryClient.cancelQueries();
  queryClient.clear();
});

function RequireAuth() {
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);
  const user = useAuthStore((s) => s.user);
  const location = useLocation();

  if (bootstrapStatus && !bootstrapStatus.initialized) {
    return <Navigate to="/setup" replace />;
  }
  if (!user) {
    const target = `${location.pathname}${location.search}${location.hash}`;
    const redirect = target && target !== "/" ? `?redirect=${encodeURIComponent(target)}` : "";
    return <Navigate to={`/auth/signin${redirect}`} replace />;
  }
  return <Outlet />;
}

function RequireGuest() {
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);
  const user = useAuthStore((s) => s.user);

  if (bootstrapStatus && !bootstrapStatus.initialized) {
    return <Navigate to="/setup" replace />;
  }
  if (user) {
    return <Navigate to="/" replace />;
  }
  return <Outlet />;
}

function RequireBootstrapGate() {
  const bootstrapStatus = useAuthStore((s) => s.bootstrapStatus);
  const user = useAuthStore((s) => s.user);

  if (bootstrapStatus?.initialized && bootstrapStatus.recoveryKeyConfirmed) {
    return <Navigate to={user ? "/" : "/auth/signin"} replace />;
  }
  return <BootstrapPage />;
}

function AppBootstrapShell() {
  const t = useT();
  const isInitialized = useAuthStore((s) => s.isInitialized);
  const initError = useAuthStore((s) => s.initError);
  const initialize = useAuthStore((s) => s.initialize);
  const user = useAuthStore((s) => s.user);
  const syncSystemAppearance = useThemeStore((s) => s.syncSystemAppearance);

  useEffect(() => {
    void initialize();
  }, [initialize]);

  useEffect(() => {
    return subscribeSystemAppearanceChange(syncSystemAppearance);
  }, [syncSystemAppearance]);

  useEffect(() => {
    if (!user) {
      syncEngine.stop();
      return;
    }
    syncEngine.start();
    const handleManualSync = () => {
      void syncEngine.pullDelta();
    };
    window.addEventListener("mokki:sync-now", handleManualSync);
    return () => {
      window.removeEventListener("mokki:sync-now", handleManualSync);
      syncEngine.stop();
    };
  }, [user]);

  if (!isInitialized) {
    return (
      <div className="min-h-dvh w-full flex items-center justify-center px-4">
        <GlassCard tier="l2" className="flex items-center gap-3 px-6 py-4">
          <img src="/icons/logo-64.png" alt="MokkiNote" width={28} height={28} className="size-7 object-contain" />
          <span className="text-[14px] text-[var(--muted-foreground)]">{t("common.loading")}</span>
        </GlassCard>
      </div>
    );
  }

  if (initError) {
    return (
      <div className="min-h-dvh w-full flex items-center justify-center px-4">
        <GlassCard tier="l3" className="w-full max-w-md space-y-4">
          <Alert variant="danger" title={t("auth.error.network")}>
            {initError}
          </Alert>
          <Button onClick={() => void initialize()} className="w-full">
            {t("common.retry")}
          </Button>
        </GlassCard>
      </div>
    );
  }

  return (
    <>
      <Routes>
        <Route path="/shares/:token" element={<PublicSharePage />} />
        <Route path="/setup" element={<RequireBootstrapGate />} />
        <Route path="/auth" element={<Navigate to="/auth/signin" replace />} />
        <Route element={<RequireGuest />}>
          <Route path="/auth/signin" element={<LoginPage />} />
        </Route>
        <Route element={<RequireAuth />}>
          <Route path="/niannian" element={<NiannianPage />} />
          <Route path="/niannian/:momentId" element={<NiannianPage />} />
          <Route element={<AppShell />}>
            <Route index element={<NotesPage mode="active" />} />
            <Route path="/archived" element={<NotesPage mode="archived" />} />
            <Route path="/notes/:id" element={<NoteDetailPage />} />
            <Route path="/mindmap" element={<Navigate to="/mindmaps" replace />} />
            <Route path="/mindmaps" element={<MindmapsPage />} />
            <Route path="/mindmaps/:mindmapId" element={<MindmapsPage />} />
            <Route path="/attachments" element={<AttachmentsPage />} />
            <Route path="/migration" element={<MigrationWizardPage />} />
            <Route path="/settings" element={<SettingsPage />} />
          </Route>
        </Route>
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      <ConflictModal />
    </>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <BrowserRouter>
        <AppBootstrapShell />
        <ToastHost />
      </BrowserRouter>
    </QueryClientProvider>
  );
}

export default App;
