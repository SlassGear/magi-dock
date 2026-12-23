// One small segmented choice, styled like the new-session agent switch.
export function Choice<T extends string>({
  label,
  value,
  options,
  disabled,
  onChange,
}: {
  label: string;
  value: T;
  options: [T, string][];
  disabled?: boolean;
  onChange: (v: T) => void;
}) {
  return (
    <div className="agent-switch" role="radiogroup" aria-label={label}>
      {options.map(([v, text]) => (
        <button
          type="button"
          role="radio"
          aria-checked={value === v}
          key={v}
          disabled={disabled}
          className={value === v ? "on" : ""}
          onClick={() => onChange(v)}
        >
          {text}
        </button>
      ))}
    </div>
  );
}
