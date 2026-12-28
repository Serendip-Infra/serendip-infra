import { Tabs } from "../components/Tabs";

/** The settings pages, as tabs across their own paths. Its own module, so the AI page can load on demand (RP-164). */
export function SettingsTabs({ current }: { current: "notifications" | "ai" | "secrets" | "domain" | "protection" | "platform" }) {
  return (
    <Tabs
      label="Settings"
      base="/settings/notifications"
      current={current}
      tabs={[
        { id: "notifications", label: "Notifications", to: "/settings/notifications" },
        { id: "ai", label: "AI", to: "/settings/ai" },
        { id: "secrets", label: "Secrets", to: "/settings/secrets" },
        { id: "domain", label: "Domain and certificates", to: "/settings/domain" },
        { id: "protection", label: "Protection", to: "/settings/protection" },
        { id: "platform", label: "Platform", to: "/settings/platform" },
      ]}
    />
  );
}
