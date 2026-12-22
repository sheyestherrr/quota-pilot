import { getLang, setLang, t, type Lang } from "../i18n";
import { Seg } from "./ui";

// Each language is named in itself, so it can be found from the other one.
const options: { value: Lang; label: React.ReactNode }[] = [
  { value: "zh-CN", label: <span lang="zh-CN">中文</span> },
  { value: "en", label: <span lang="en">English</span> },
];

export function LanguageSwitch() {
  return <Seg label={t("Language")} value={getLang()} onChange={setLang} options={options} />;
}
