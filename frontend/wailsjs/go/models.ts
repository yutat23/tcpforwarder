export namespace main {
	
	export class Log {
	    time: string;
	    ruleId: string;
	    level: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new Log(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.time = source["time"];
	        this.ruleId = source["ruleId"];
	        this.level = source["level"];
	        this.message = source["message"];
	    }
	}
	export class Rule {
	    id: string;
	    name: string;
	    group: string;
	    listenHost: string;
	    listenPort: number;
	    targetHost: string;
	    targetPort: number;
	    enabled: boolean;
	    notes: string;
	    createdAt: string;
	    updatedAt: string;
	    status: string;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new Rule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.group = source["group"];
	        this.listenHost = source["listenHost"];
	        this.listenPort = source["listenPort"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.enabled = source["enabled"];
	        this.notes = source["notes"];
	        this.createdAt = source["createdAt"];
	        this.updatedAt = source["updatedAt"];
	        this.status = source["status"];
	        this.error = source["error"];
	    }
	}
	export class AppState {
	    rules: Rule[];
	    logs: Log[];
	    connections: Record<string, number>;
	    operationError?: string;
	
	    static createFrom(source: any = {}) {
	        return new AppState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rules = this.convertValues(source["rules"], Rule);
	        this.logs = this.convertValues(source["logs"], Log);
	        this.connections = source["connections"];
	        this.operationError = source["operationError"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class AutoLaunchState {
	    enabled: boolean;
	    available: boolean;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new AutoLaunchState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.available = source["available"];
	        this.message = source["message"];
	    }
	}
	

}

