// Entry of the React + Mantine bundle (web/dist/app.js and app.css). The rest of the review
// page is still plain scripts sharing window.RV; React parts mount into elements those
// scripts or the shells create, through window.RVReact.mount.
//
// CSP notes: MantineProvider would add <style> tags for theme variables and global classes,
// which style-src 'self' blocks. Both are turned off; the default theme's variables and the
// global styles come from the stylesheets imported below instead. Avoid props that need
// runtime <style> tags (hiddenFrom/visibleFrom, lightHidden/darkHidden, responsive style
// props). Inline style objects are fine: React sets them through CSSOM, which CSP allows.
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { MantineProvider } from '@mantine/core';
import { DecisionMenu } from './DecisionMenu.jsx';

// Mantine's CSS, in @layer mantine so the page's own unlayered review.css still wins.
// Import each component's styles/<Name>.layer.css next to the component that uses it.
import '@mantine/core/styles/default-css-variables.layer.css';
import '@mantine/core/styles/baseline.layer.css';
import '@mantine/core/styles/global.layer.css';

const roots = new WeakMap();

// mount renders a React element into el inside the Mantine provider; calling it again on the
// same element re-renders in place. Returns a function that unmounts it.
export function mount(el, element) {
  let root = roots.get(el);
  if (!root) {
    root = createRoot(el);
    roots.set(el, root);
  }
  root.render(
    <StrictMode>
      <MantineProvider withCssVariables={false} withGlobalClasses={false} defaultColorScheme="auto">
        {element}
      </MantineProvider>
    </StrictMode>,
  );
  return () => {
    root.unmount();
    roots.delete(el);
  };
}

// renderDecisionMenu draws the footer's decision menu into el (or redraws it with new props).
// props: decisions ([value, label] pairs), armed, busy, onDecide(value), onClose().
export function renderDecisionMenu(el, props) {
  return mount(el, <DecisionMenu {...props} />);
}
