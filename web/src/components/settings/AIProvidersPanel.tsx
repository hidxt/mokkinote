import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Edit3, Plus, Sparkles, Star, Trash2, Wifi } from "lucide-react";
import { type FormEvent, useState } from "react";
import {
  type AdminAIProvider,
  adminAiApi,
  type AIProviderType,
} from "@/api/niannian";
import { Button, GlassCard, Input, toast } from "@/components/ui";
import { useT } from "@/i18n";

const PROVIDER_TYPES: Array<{ value: AIProviderType; label: string; defaultUrl: string }> = [
  { value: "openai_compatible", label: "OpenAI Compatible", defaultUrl: "https://api.openai.com/v1" },
  { value: "anthropic", label: "Anthropic Claude", defaultUrl: "https://api.anthropic.com" },
  { value: "gemini", label: "Google Gemini", defaultUrl: "https://generativelanguage.googleapis.com" },
];

export function AIProvidersPanel() {
  const t = useT();
  const queryClient = useQueryClient();

  const [formOpen, setFormOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [name, setName] = useState("");
  const [providerType, setProviderType] = useState<AIProviderType>("openai_compatible");
  const [baseUrl, setBaseUrl] = useState("https://api.openai.com/v1");
  const [apiKey, setApiKey] = useState("");
  const [chatModel, setChatModel] = useState("");
  const [visionModel, setVisionModel] = useState("");
  const [sttModel, setSttModel] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [isDefault, setIsDefault] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [testingId, setTestingId] = useState<string | null>(null);

  const providersQuery = useQuery({
    queryKey: ["admin-ai-providers"],
    queryFn: ({ signal }) => adminAiApi.listProviders(signal).then((r) => r.data.items),
  });

  const providers = providersQuery.data ?? [];

  const resetForm = () => {
    setEditingId(null);
    setName("");
    setProviderType("openai_compatible");
    setBaseUrl("https://api.openai.com/v1");
    setApiKey("");
    setChatModel("");
    setVisionModel("");
    setSttModel("");
    setEnabled(true);
    setIsDefault(providers.length === 0);
    setFormOpen(false);
  };

  const openEdit = (item: AdminAIProvider) => {
    setEditingId(item.id);
    setName(item.name);
    setProviderType(item.providerType);
    setBaseUrl(item.baseUrl);
    setApiKey("");
    setChatModel(item.chatModel);
    setVisionModel(item.visionModel);
    setSttModel(item.sttModel);
    setEnabled(item.enabled);
    setIsDefault(item.isDefault);
    setFormOpen(true);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !baseUrl.trim() || (!editingId && !apiKey.trim())) return;
    setSubmitting(true);
    try {
      if (editingId) {
        await adminAiApi.updateProvider(editingId, {
          name: name.trim(),
          providerType,
          baseUrl: baseUrl.trim(),
          ...(apiKey.trim() ? { apiKey: apiKey.trim() } : {}),
          chatModel: chatModel.trim(),
          visionModel: visionModel.trim(),
          sttModel: sttModel.trim(),
          enabled,
          isDefault,
        });
      } else {
        await adminAiApi.createProvider({
          name: name.trim(),
          providerType,
          baseUrl: baseUrl.trim(),
          apiKey: apiKey.trim(),
          chatModel: chatModel.trim(),
          visionModel: visionModel.trim(),
          sttModel: sttModel.trim(),
          enabled,
          isDefault,
        });
      }
      resetForm();
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["admin-ai-providers"] }),
        queryClient.invalidateQueries({ queryKey: ["niannian-settings"] }),
      ]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setSubmitting(false);
    }
  };

  const handleSetDefault = async (item: AdminAIProvider) => {
    try {
      await adminAiApi.updateProvider(item.id, { isDefault: true, enabled: true });
      await queryClient.invalidateQueries({ queryKey: ["admin-ai-providers"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleToggleEnabled = async (item: AdminAIProvider) => {
    try {
      await adminAiApi.updateProvider(item.id, { enabled: !item.enabled });
      await queryClient.invalidateQueries({ queryKey: ["admin-ai-providers"] });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  const handleTest = async (item: AdminAIProvider) => {
    setTestingId(item.id);
    try {
      const res = await adminAiApi.testProvider(item.id);
      if (res.data.ok) {
        toast.success(t("settings.ai.testOk", { ms: res.data.latencyMs }));
      } else {
        toast.error(t("settings.ai.testFail", { detail: res.data.errorDetail || "Failed" }));
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    } finally {
      setTestingId(null);
    }
  };

  const handleDelete = async (item: AdminAIProvider) => {
    try {
      await adminAiApi.deleteProvider(item.id);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["admin-ai-providers"] }),
        queryClient.invalidateQueries({ queryKey: ["niannian-settings"] }),
      ]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("auth.error.network"));
    }
  };

  return (
    <GlassCard tier="l2" data-testid="admin-ai-providers-panel" className="p-5 space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="space-y-1 max-w-2xl">
          <h2 className="flex items-center gap-2 text-[15px] font-semibold">
            <Sparkles className="size-4 text-[var(--primary)]" aria-hidden="true" />
            {t("settings.ai.title")}
          </h2>
          <p className="text-[12px] text-[var(--muted-foreground)] leading-relaxed">
            {t("settings.ai.desc")}
          </p>
        </div>

        <Button
          size="sm"
          data-testid="admin-ai-add-btn"
          onClick={() => {
            if (formOpen && !editingId) {
              resetForm();
            } else {
              resetForm();
              setFormOpen(true);
            }
          }}
        >
          <Plus className="size-4" aria-hidden="true" />
          {t("settings.ai.add")}
        </Button>
      </div>

      {formOpen && (
        <form
          onSubmit={handleSubmit}
          data-testid="admin-ai-provider-form"
          className="rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--card)]/80 p-4 space-y-3"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Input
              label={t("settings.ai.name")}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="OpenAI / DeepSeek / Claude"
              required
            />

            <label className="flex flex-col gap-1 text-[12px] text-[var(--muted-foreground)]">
              <span>{t("settings.ai.type")}</span>
              <select
                value={providerType}
                onChange={(e) => {
                  const next = e.target.value as AIProviderType;
                  setProviderType(next);
                  const found = PROVIDER_TYPES.find((p) => p.value === next);
                  if (found && !editingId) setBaseUrl(found.defaultUrl);
                }}
                className="h-10 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)] px-2.5 text-[13px] text-[var(--foreground)]"
              >
                {PROVIDER_TYPES.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
            </label>
          </div>

          <Input
            label={t("settings.ai.baseUrl")}
            value={baseUrl}
            onChange={(e) => setBaseUrl(e.target.value)}
            placeholder="https://api.openai.com/v1"
            required
          />

          <Input
            type="password"
            label={t("settings.ai.apiKey")}
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
            placeholder={editingId ? "••••••••" : "sk-..."}
            required={!editingId}
          />

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <Input
              label={t("settings.ai.chatModel")}
              value={chatModel}
              onChange={(e) => setChatModel(e.target.value)}
              placeholder="gpt-4o-mini"
            />
            <Input
              label={t("settings.ai.visionModel")}
              value={visionModel}
              onChange={(e) => setVisionModel(e.target.value)}
              placeholder="gpt-4o"
            />
            <Input
              label={t("settings.ai.sttModel")}
              value={sttModel}
              onChange={(e) => setSttModel(e.target.value)}
              placeholder="whisper-1"
            />
          </div>

          <div className="flex flex-wrap items-center gap-4 text-[13px]">
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              <span>{t("settings.ai.enabled")}</span>
            </label>
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input type="checkbox" checked={isDefault} onChange={(e) => setIsDefault(e.target.checked)} />
              <span>{t("settings.ai.setDefault")}</span>
            </label>
          </div>

          <div className="flex items-center gap-2">
            <Button type="submit" size="sm" loading={submitting}>
              {t("common.save")}
            </Button>
            <Button type="button" variant="ghost" size="sm" onClick={resetForm}>
              {t("common.cancel")}
            </Button>
          </div>
        </form>
      )}

      {providers.length === 0 ? (
        <p className="text-[13px] text-[var(--muted-foreground)]">{t("common.empty")}</p>
      ) : (
        <ul className="space-y-2.5">
          {providers.map((item) => (
            <li
              key={item.id}
              data-testid={`admin-ai-provider-${item.id}`}
              className="flex flex-wrap items-center justify-between gap-3 rounded-[var(--radius-sm)] border border-[var(--border)] bg-[var(--card)]/75 p-3.5 text-[13px]"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2 font-medium">
                  <span>{item.name}</span>
                  <span className="rounded bg-[var(--muted)] px-1.5 py-0.5 font-mono text-[11px] text-[var(--muted-foreground)]">
                    {item.providerType}
                  </span>
                  {item.isDefault && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-[var(--primary)]/15 px-2 py-0.5 text-[11px] text-[var(--primary)]">
                      <CheckCircle2 className="size-3" aria-hidden="true" />
                      {t("settings.ai.defaultBadge")}
                    </span>
                  )}
                  {!item.enabled && (
                    <span className="rounded-full bg-[var(--muted)] px-2 py-0.5 text-[11px] text-[var(--muted-foreground)]">
                      {t("settings.ai.disabled")}
                    </span>
                  )}
                </div>
                <div className="text-[11px] font-mono text-[var(--muted-foreground)] break-all">
                  {item.baseUrl} · Key: {item.apiKeyHint}
                </div>
                <div className="text-[11px] text-[var(--muted-foreground)]">
                  Chat: {item.chatModel || "-"} · Vision: {item.visionModel || "-"} · STT: {item.sttModel || "-"}
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  size="sm"
                  variant="secondary"
                  loading={testingId === item.id}
                  onClick={() => void handleTest(item)}
                >
                  <Wifi className="size-3.5" aria-hidden="true" />
                  {t("settings.ai.test")}
                </Button>
                {!item.isDefault && (
                  <Button size="sm" variant="ghost" onClick={() => void handleSetDefault(item)}>
                    <Star className="size-3.5" aria-hidden="true" />
                    {t("settings.ai.setDefault")}
                  </Button>
                )}
                <Button size="sm" variant="ghost" onClick={() => void handleToggleEnabled(item)}>
                  {item.enabled ? t("settings.ai.disabled") : t("settings.ai.enabled")}
                </Button>
                <Button size="icon" variant="ghost" aria-label={t("common.edit")} onClick={() => openEdit(item)}>
                  <Edit3 className="size-4" aria-hidden="true" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("common.delete")}
                  onClick={() => void handleDelete(item)}
                >
                  <Trash2 className="size-4 text-[var(--destructive)]" aria-hidden="true" />
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </GlassCard>
  );
}
