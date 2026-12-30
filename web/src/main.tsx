import "@fontsource-variable/ibm-plex-sans";
import "@fontsource/ibm-plex-mono/latin-400.css";
import "@fontsource/ibm-plex-sans-arabic/arabic-400.css";
import "@fontsource/ibm-plex-sans-arabic/arabic-600.css";
import "./styles.css";
import { createRoot } from "react-dom/client";
import { applyTheme } from "./theme";
import { App } from "./App";

applyTheme();
createRoot(document.getElementById("root")!).render(<App />);
