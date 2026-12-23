// The decision control in the review page's footer: one button that opens a Mantine Menu of
// the decisions, upward from the footer. Tapping a decision sends it at once (there is no
// Submit). Reject needs a second tap: the first one arms it, so its item stays open and
// reads "Tap again to reject" until panel.js disarms it (4 s, or the menu closes).
//
// panel.js owns the state (armed, busy) and the action (RV.decide); this component only draws
// it, and is re-rendered through window.RVReact.renderDecisionMenu whenever that state changes.
import { Menu } from '@mantine/core';

import '@mantine/core/styles/UnstyledButton.layer.css';
import '@mantine/core/styles/Popover.layer.css';
import '@mantine/core/styles/Menu.layer.css';

export function DecisionMenu({ decisions, armed, busy, onDecide, onClose }) {
  return (
    <Menu
      position="top-end"
      width="target"
      offset={8}
      // Always open upward: the footer is at the bottom of the screen, and flipping would cover it.
      middlewares={{ flip: false, shift: true }}
      // RV.decide may move focus to the note field; giving it back to the button would undo that.
      returnFocus={false}
      onClose={onClose}
      classNames={{ dropdown: 'rv-menu', item: 'rv-menu-item' }}
    >
      <Menu.Target>
        <button type="button" id="decide-open" className="btn primary decide-open" disabled={busy}>
          Decide <span className="caret" aria-hidden="true">▴</span>
        </button>
      </Menu.Target>
      <Menu.Dropdown aria-label="Decision">
        {decisions.map(([value, label]) => {
          const reject = value === 'rejected';
          return (
            <Menu.Item
              key={value}
              data-decision={value}
              data-armed={reject && armed ? 'true' : undefined}
              color={reject ? 'red' : undefined}
              disabled={busy}
              // The first tap on Reject only arms it, so the menu stays open for the second.
              closeMenuOnClick={reject ? armed : true}
              onClick={() => onDecide(value)}
            >
              {reject && armed ? 'Tap again to reject' : label}
            </Menu.Item>
          );
        })}
      </Menu.Dropdown>
    </Menu>
  );
}
