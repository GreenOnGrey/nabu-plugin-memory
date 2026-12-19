import type { i18n as I18n } from "i18next";
import en from "../locales/en.json";
import ru from "../locales/ru.json";
import de from "../locales/de.json";
import es from "../locales/es.json";
import zh from "../locales/zh.json";

// Only the helpers used by the memory screens; the i18n instance comes from the host.
export const LANGUAGES = ["en", "ru", "de", "es", "zh"] as const;
export type Language = (typeof LANGUAGES)[number];
export function intlLocale(lng: string): string {
  return lng === "ru" ? "ru-RU" : lng === "de" ? "de-DE" : lng === "es" ? "es-ES" : lng === "zh" ? "zh-CN" : "en-US";
}

const pluginMessages: Record<Language, unknown> = { en, ru, de, es, zh };

/** FTR.NAB.MEM-0004: the memory screens carry their own strings; the host
 * i18n instance is shared through the Module Federation singletons. */
export function installPluginMessages(i18n: I18n): void {
  for (const lng of LANGUAGES) {
    i18n.addResourceBundle(lng, "translation", pluginMessages[lng], true, true);
  }
}
