// OpenRouter provider badges from deepseek/deepseek-v4.1-flash-1214#providers.
// Match endpoint slugs and display aliases without guessing from partial names.
import catalog from "./provider-icons.json";

export function providerIcon(name = "") {
  const key = name.split("/", 1)[0].toLowerCase().replace(/[^a-z0-9]/g, "");
  const aliases: Record<string, string> = catalog.aliases;
  const icons: Record<string, string> = catalog.icons;
  const id = Object.prototype.hasOwnProperty.call(aliases, key) ? aliases[key] : key;
  return Object.prototype.hasOwnProperty.call(icons, id) ? icons[id] : undefined;
}
