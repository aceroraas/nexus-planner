import { normalizeSecretSuffix } from '../secrets'

type Props = {
  label: string
  prefix: string
  value: string
  onChange: (value: string) => void
}

export function SecretNameField({ label, prefix, value, onChange }: Props) {
  return (
    <label>
      {label}
      <span className="secret-name-input">
        <span className="secret-prefix">{prefix}</span>
        <input
          value={value}
          onChange={(e) => onChange(normalizeSecretSuffix(e.target.value))}
          placeholder="SUPER_SECRETO"
          maxLength={128 - prefix.length}
          autoComplete="off"
          spellCheck={false}
        />
      </span>
    </label>
  )
}
