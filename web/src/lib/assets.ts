// public/ 下的文件由 Vite 直接复制到 embed 目录根，运行时以 /assets/ 前缀访问。
// 通过常量绑定路径，避免构建期把这些 URL 误当作模块依赖解析。
export const markURL = "/assets/mark.svg";
export const orbitURL = "/assets/orbit.svg";
export const iconsURL = "/assets/icons.svg";
