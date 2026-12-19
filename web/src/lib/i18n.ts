// Only the helpers used by the memory screens; the i18n instance comes from the host.
export const LANGUAGES = ["en", "ru", "de", "es", "zh"] as const;
export type Language = (typeof LANGUAGES)[number];
export function intlLocale(lng: string): string {
  return lng === "ru" ? "ru-RU" : lng === "de" ? "de-DE" : lng === "es" ? "es-ES" : lng === "zh" ? "zh-CN" : "en-US";
}
