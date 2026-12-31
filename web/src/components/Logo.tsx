import {
  UnitLoading,
  UnitLockup,
  UnitLogo,
  UNITS,
  type UnitId,
} from "slassgear-vi/sg-00";

// SG-00 Magi Dock marks. The drawings and their motion are generated
// in the slassgear-vi package; this file only sets the sizes used here.

// Sidebar header: animated cartridge, pixel wordmark and unit number.
export function LogoLockup() {
  return (
    <span className="brand-lockup sg-host">
      <UnitLockup />
      <span className="brand-code">[SG-00]</span>
    </span>
  );
}

// Pairing screen: the full cartridge.
export function LogoMark() {
  return <UnitLogo size={96} />;
}

// Connecting: the cartridge goes into its slot, three LEDs light and the
// agents take their seats. Disconnected: half ejected, red LEDs.
export function LogoConnecting({ error = false }: { error?: boolean }) {
  return <UnitLoading error={error} />;
}

// The other units, for the series list in About.
export const OTHER_UNITS = UNITS.filter((u) => u.id !== "00");

export function SeriesMark({ id }: { id: UnitId }) {
  return <UnitLogo id={id} size={24} still />;
}
