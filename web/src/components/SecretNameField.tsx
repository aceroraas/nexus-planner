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
          name="nexus-secret-name"
          placeholder="SUPER_SECRETO"
          maxLength={128 - prefix.length}
          autoComplete="off"
          data-form-type="other"
          data-lpignore="true"
          data-1p-ignore="true"
          spellCheck={false}
        />
      </span>
    </label>
  )
}
