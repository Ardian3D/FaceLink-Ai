import { useEffect, useRef, useState } from 'react'
import { X } from 'lucide-react'
import type { LiveAdapter } from '../lib/live'

export function OperatorLogin({ adapter, onClose, onSuccess }:{
  adapter:LiveAdapter; onClose():void; onSuccess():void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const controller = useRef<AbortController | null>(null)
  const [email,setEmail] = useState('')
  const [code,setCode] = useState('')
  const [challenge,setChallenge] = useState('')
  const [pending,setPending] = useState(false)
  const [error,setError] = useState('')
  useEffect(() => {
    dialog.current?.showModal()
    return () => controller.current?.abort()
  },[])

  async function submit(event:React.FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (controller.current) return
    const request = new AbortController()
    controller.current = request
    setPending(true)
    setError('')
    try {
      if (challenge) {
        await adapter.verifyCode(challenge,code,request.signal)
        onSuccess()
      } else {
        setChallenge(await adapter.requestCode(email,request.signal))
      }
    } catch (error) {
      if (!request.signal.aborted) setError(error instanceof Error ? error.message : 'Account service unavailable.')
    } finally {
      controller.current = null
      if (!request.signal.aborted) setPending(false)
    }
  }
  return <dialog ref={dialog} className="operator-login" onCancel={onClose} aria-labelledby="operator-title">
    <header><h2 id="operator-title">Sign in to Live</h2><button className="square" aria-label="Close sign-in" onClick={onClose}><X size={16}/></button></header>
    <p>{challenge ? 'If your account is eligible, a code will arrive by email.' : 'Use your registered FaceLink Admin email.'}</p>
    <form onSubmit={submit}>
      {challenge
        ? <label>Email code<input autoComplete="one-time-code" inputMode="numeric" maxLength={8} pattern="[0-9]{4,8}" required value={code} onChange={e => setCode(e.target.value)}/></label>
        : <label>Admin email<input type="email" autoComplete="email" maxLength={254} required value={email} onChange={e => setEmail(e.target.value)}/></label>}
      {error && <p role="alert">{error}</p>}
      <footer>{challenge && <button type="button" className="outline-button" disabled={pending} onClick={() => {setChallenge('');setCode('');setError('')}}>Change email</button>}
        <button className="play-button" disabled={pending}>{pending ? 'Please wait…' : challenge ? 'Verify and sign in' : 'Send code'}</button></footer>
    </form>
  </dialog>
}
